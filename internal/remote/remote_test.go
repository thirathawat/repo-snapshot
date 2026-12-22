package remote

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thirathawat/repo-snapshot/internal/gittest"
	"github.com/thirathawat/repo-snapshot/internal/object"
)

func TestParseURL(t *testing.T) {
	for _, text := range []string{"https://example.com/repo.git", "http://127.0.0.1:8080/repo"} {
		if got, err := ParseURL(text); err != nil || got.String() != text {
			t.Errorf("ParseURL(%q) = %v, %v, want the same URL", text, got, err)
		}
	}
}

func TestParseURLRejectsUnsupportedURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want string
	}{
		{"password", "https://user:secret@example.com/repo", "login"},
		{"user name", "https://user@example.com/repo", "login"},
		{"invalid port", "https://user:secret@example.com:port/repo", "invalid URL"},
		{"no server", "https:///repo", "invalid URL"},
		{"port without a server", "http://:1/repo", "invalid URL"},
		{"SSH URL", "ssh://git@example.com/repo", "https://"},
		{"SSH address", "git@example.com:user/repo", "https://"},
		{"no scheme", "example.com/repo", "https://"},
		{"empty", "", "https://"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseURL(tt.url)
			if err == nil {
				t.Fatalf("ParseURL(%q) = %v, want an error", tt.url, got)
			}
			if !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "secret") {
				t.Errorf("ParseURL(%q) error = %q, want it to contain %q and no password", tt.url, err, tt.want)
			}
		})
	}
}

func TestFetch(t *testing.T) {
	dir := gittest.Init(t)
	first := commit(t, dir, "first")
	gittest.Run(t, dir, "tag", "light")
	gittest.Run(t, dir, "tag", "--annotate", "--message=Release", "annotated")
	gittest.Run(t, dir, "tag", "--annotate", "--message=Again", "nested", "annotated")
	gittest.Run(t, dir, "branch", "feature/one")
	gittest.Run(t, dir, "branch", "same")
	second := commit(t, dir, "second")
	gittest.Run(t, dir, "tag", "same")
	url := gittest.Serve(t, dir)

	tests := []struct {
		ref  string
		want string
	}{
		{"HEAD", second},
		{"main", second},
		{"feature/one", first},
		{"light", first},
		{"annotated", first},
		{"nested", first},
		{"refs/heads/same", first},
		{"refs/tags/same", second},
		{first, first},
		{strings.ToUpper(first), first},
	}
	for _, tt := range tests {
		t.Run(tt.ref, func(t *testing.T) {
			hash, objects, err := fetch(t.Context(), t, url, tt.ref)
			if err != nil {
				t.Fatal(err)
			}
			if hash.String() != tt.want {
				t.Errorf("Fetch() commit = %s, want %s", hash, tt.want)
			}
			counts := map[object.Type]int{}
			for _, fetched := range objects {
				counts[fetched.Type]++
			}
			if counts[object.Commit] != 1 || counts[object.Blob] == 0 {
				t.Errorf("Fetch() returned %d commits and %d files, want 1 commit and its files", counts[object.Commit], counts[object.Blob])
			}
		})
	}
}

func TestFetchLargeRepository(t *testing.T) {
	dir := gittest.Init(t)
	// Random data doesn't compress, so the pack needs several packets.
	random := make([]byte, 300_000)
	if _, err := rand.NewChaCha8([32]byte{}).Read(random); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "random"), random, 0o644); err != nil {
		t.Fatal(err)
	}
	want := commit(t, dir, "first")

	hash, objects, err := fetch(t.Context(), t, gittest.Serve(t, dir), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	blob := object.Object{Type: object.Blob, Data: random}
	if got := objects[blob.Hash()]; hash.String() != want || string(got.Data) != string(random) {
		t.Errorf("Fetch() = commit %s with a file of %d bytes, want %s with %d", hash, len(got.Data), want, len(random))
	}
}

func TestFetchReportsErrors(t *testing.T) {
	dir := gittest.Init(t)
	commit(t, dir, "first")
	gittest.Run(t, dir, "branch", "same")
	gittest.Run(t, dir, "tag", "same")
	gittest.Run(t, dir, "tag", "files", "HEAD^{tree}")
	url := gittest.Serve(t, dir)
	empty := gittest.Serve(t, gittest.Init(t))
	sha256Dir := t.TempDir()
	gittest.Run(t, sha256Dir, "init", "--quiet", "--object-format=sha256")
	commit(t, sha256Dir, "first")
	sha256 := gittest.Serve(t, sha256Dir)

	tests := []struct {
		name string
		url  string
		ref  string
		want string
	}{
		{"missing ref", url, "missing", `no branch or tag "missing"`},
		{"missing full ref", url, "refs/heads/missing", `no ref "refs/heads/missing"`},
		{"prefix of a ref", url, "mai", `no branch or tag "mai"`},
		{"empty ref", url, "", `no branch or tag ""`},
		{"branch and tag with the same name", url, "same", "use refs/heads/same or refs/tags/same"},
		{"commit that isn't on the server", url, strings.Repeat("1", 40), strings.Repeat("1", 40)},
		{"tag of a directory", url, "files", "tree"},
		{"no commits", empty, "HEAD", `no ref "HEAD"`},
		{"SHA-256 repository", sha256, "HEAD", "SHA-256"},
		{"no server", "http://127.0.0.1:1/repo", "HEAD", "refused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hash, _, err := fetch(t.Context(), t, tt.url, tt.ref)
			if err == nil {
				t.Fatalf("Fetch() = %s, want an error", hash)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Fetch() error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestFetchRejectsInvalidResponse(t *testing.T) {
	const (
		commitHash  = "ce013625030ba8dba906f756967f9e9ca394464a"
		advertised  = "000eversion 2\n0000"
		listed      = "0032" + commitHash + " HEAD\n0000"
		packSection = "000dpackfile\n"
	)
	tests := []struct {
		name      string
		responses []string
		want      string
	}{
		{"web page", []string{"<!DOCTYPE html>"}, "packet"},
		{"protocol version 0", []string{"001e# service=git-upload-pack\n0000003f" + commitHash + " HEAD\x00side-band-64k\n0000"}, "protocol version 2"},
		{"no ref list", []string{advertised, ""}, "EOF"},
		{"ref without a name", []string{advertised, "002d" + commitHash + "\n0000"}, "ref"},
		{"ref with an invalid hash", []string{advertised, "000dabc HEAD\n0000"}, "hash"},
		{"no pack after a service header", []string{"001e# service=git-upload-pack\n0000" + advertised, listed, "0000"}, "no packfile"},
		{"error with control characters", []string{"0010ERR \x1b[31mred"}, `"\x1b[31mred"`},
		{"no pack", []string{advertised, listed, "0000"}, "pack"},
		{"pack that ends early", []string{advertised, listed, packSection + "0009\x01PACK"}, "EOF"},
		{"corrupt pack", []string{advertised, listed, packSection + "0009\x01PACK0000"}, "packfile"},
		{"error while sending the pack", []string{advertised, listed, packSection + "000c\x02working000e\x03too large0000"}, "too large"},
		{"unknown band", []string{advertised, listed, packSection + "0009\x04PACK0000"}, "band"},
		{"packet without a band", []string{advertised, listed, packSection + "00040000"}, "band"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			responses := tt.responses
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Write([]byte(responses[0])) //nolint:errcheck // The client reports a missing response.
				responses = responses[1:]
			}))
			defer server.Close()
			_, _, err := fetch(t.Context(), t, server.URL, "HEAD")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Fetch() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestFetchReportsHTTPStatus(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, "login"},
		{http.StatusNotFound, "404"},
		{http.StatusInternalServerError, "500"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}))
			defer server.Close()
			_, _, err := fetch(t.Context(), t, server.URL, "HEAD")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Fetch() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestFetchEscapesHTTPStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_, err = conn.Write([]byte("HTTP/1.1 500 \x1b[31mred\r\nContent-Length: 0\r\n\r\n"))
		if err := errors.Join(err, conn.Close()); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	_, _, err := fetch(t.Context(), t, server.URL, "HEAD")
	if err == nil || !strings.Contains(err.Error(), `"500 \x1b[31mred"`) {
		t.Errorf("Fetch() error = %q, want the escaped status", err)
	}
}

func TestFetchIgnoresQueryAndFragment(t *testing.T) {
	dir := gittest.Init(t)
	want := commit(t, dir, "first")
	url := gittest.Serve(t, dir)
	for _, suffix := range []string{"?tab=readme", "#readme", "?tab=readme#readme"} {
		hash, _, err := fetch(t.Context(), t, url+suffix, "HEAD")
		if err != nil || hash.String() != want {
			t.Errorf("Fetch() of the URL with %s = %s, %v, want %s", suffix, hash, err, want)
		}
	}
}

func TestFetchFollowsRedirect(t *testing.T) {
	dir := gittest.Init(t)
	want := commit(t, dir, "first")
	target := gittest.Serve(t, dir)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s went to the old address", r.Method, r.URL)
		}
		http.Redirect(w, r, target+strings.TrimPrefix(r.URL.Path, "/old")+"?"+r.URL.RawQuery, http.StatusMovedPermanently)
	}))
	defer server.Close()

	for _, url := range []string{server.URL + "/old", server.URL + "/old/"} {
		hash, _, err := fetch(t.Context(), t, url, "HEAD")
		if err != nil || hash.String() != want {
			t.Errorf("Fetch(%q) = %s, %v, want %s", url, hash, err, want)
		}
	}
}

func TestFetchStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()
	if _, _, err := fetch(ctx, t, server.URL, "HEAD"); !errors.Is(err, context.Canceled) {
		t.Errorf("Fetch() error = %v, want %v", err, context.Canceled)
	}
}

// fetch calls Fetch with a URL that must be valid.
func fetch(ctx context.Context, t *testing.T, repoURL, ref string) (object.Hash, map[object.Hash]object.Object, error) {
	t.Helper()
	parsed, err := ParseURL(repoURL)
	if err != nil {
		t.Fatal(err)
	}
	return Fetch(ctx, parsed, ref)
}

// commit adds a file with the given name to the repository in dir, commits every file, and returns the commit's hash.
func commit(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
	gittest.Run(t, dir, "add", ".")
	gittest.Run(t, dir, "commit", "--quiet", "--message="+name)
	return strings.TrimSpace(gittest.Run(t, dir, "rev-parse", "HEAD"))
}
