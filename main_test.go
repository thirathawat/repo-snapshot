package main

import (
	"bytes"
	"errors"
	"flag"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/thirathawat/repo-snapshot/internal/gittest"
)

func TestParseConfig(t *testing.T) {
	tests := []struct {
		args []string
		want config
	}{
		{[]string{"https://example.com/repo", "dir"}, config{ref: "HEAD", dir: "dir"}},
		{[]string{"-ref", "v1", "https://example.com/repo", "."}, config{ref: "v1", dir: "."}},
	}
	for _, tt := range tests {
		got, err := parseConfig(tt.args, t.Output())
		if err != nil {
			t.Errorf("parseConfig(%q) error = %v", tt.args, err)
			continue
		}
		if got.ref != tt.want.ref || got.dir != tt.want.dir || got.url.String() != "https://example.com/repo" {
			t.Errorf("parseConfig(%q) = ref %q, dir %q, URL %s, want ref %q, dir %q and the URL",
				tt.args, got.ref, got.dir, got.url, tt.want.ref, tt.want.dir)
		}
	}
}

func TestParseConfigRejectsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"https://example.com/repo"},
		{"https://example.com/repo", "dir", "-ref"},
		{"-unknown", "https://example.com/repo", "dir"},
		{"example.com/repo", "dir"},
		{"https://example.com/repo", ""},
	} {
		if got, err := parseConfig(args, t.Output()); err == nil || errors.Is(err, flag.ErrHelp) {
			t.Errorf("parseConfig(%q) = %+v, %v, want an error", args, got, err)
		}
	}
}

func TestCommand(t *testing.T) {
	command := build(t)
	repo := gittest.Init(t)
	for name, content := range map[string]string{"file.txt": "old", "dir/nested/run.sh": "#!/bin/sh\n", "ไทย.txt": "สวัสดี"} {
		path := filepath.Join(repo, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o777)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("dir/nested", filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}
	gittest.Run(t, repo, "add", ".")
	gittest.Run(t, repo, "commit", "--quiet", "--message=First")
	gittest.Run(t, repo, "tag", "--annotate", "--message=Release", "v1")
	want := readFiles(t, repo)
	first := gittest.Run(t, repo, "rev-parse", "HEAD")
	gittest.Run(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+strings.TrimSpace(first)+",vendor/module")
	gittest.Run(t, repo, "commit", "--quiet", "--message=Second")
	second := gittest.Run(t, repo, "rev-parse", "HEAD")
	url := gittest.Serve(t, repo)

	t.Run("tag", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "dir")
		stdout, stderr, status := runCommand(t, command, "-ref", "v1", url, dir)
		if status != 0 || stdout != first || stderr != "" {
			t.Errorf("status %d, output %q, errors %q, want the hash %q", status, stdout, stderr, first)
		}
		if got := readFiles(t, dir); !maps.Equal(got, want) {
			t.Errorf("files = %q, want %q", got, want)
		}
	})
	t.Run("submodule", func(t *testing.T) {
		stdout, stderr, status := runCommand(t, command, url, t.TempDir())
		if status != 0 || stdout != second || !strings.Contains(stderr, `"vendor/module" is a submodule`) {
			t.Errorf("status %d, output %q, errors %q, want the hash %q and a warning", status, stdout, stderr, second)
		}
	})
	t.Run("missing ref", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "dir")
		stdout, stderr, status := runCommand(t, command, "-ref", "missing", url, dir)
		if status != 1 || stdout != "" || !strings.Contains(stderr, `no branch or tag "missing"`) {
			t.Errorf("status %d, output %q, errors %q, want status 1 and the reason", status, stdout, stderr)
		}
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the directory exists after an error: %v", err)
		}
	})
	t.Run("invalid arguments", func(t *testing.T) {
		stdout, stderr, status := runCommand(t, command, url)
		if status != 2 || stdout != "" || !strings.Contains(stderr, "-help") {
			t.Errorf("status %d, output %q, errors %q, want status 2 and a hint", status, stdout, stderr)
		}
	})
	t.Run("invalid URL", func(t *testing.T) {
		_, stderr, status := runCommand(t, command, "example.com/repo", t.TempDir())
		if status != 2 || !strings.HasPrefix(stderr, "repo-snapshot: the repository needs a URL") {
			t.Errorf("status %d, errors %q, want status 2 and the reason", status, stderr)
		}
	})
	t.Run("help", func(t *testing.T) {
		stdout, stderr, status := runCommand(t, command, "-help")
		if status != 0 || stderr != "" || !strings.Contains(stdout, "repo-snapshot [-ref NAME] URL DIR") || !strings.Contains(stdout, "-ref name") {
			t.Errorf("status %d, output %q, errors %q, want the usage", status, stdout, stderr)
		}
	})
}

func TestCommandChecksDirectoryBeforeDownload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("the command sent a request for %s", r.URL)
	}))
	defer server.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, stderr, status := runCommand(t, build(t), server.URL, dir); status != 1 || !strings.Contains(stderr, "isn't empty") {
		t.Errorf("status %d, errors %q, want status 1 and the reason", status, stderr)
	}
}

func TestCommandEscapesErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://\u009b31mred.invalid/")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()
	_, stderr, status := runCommand(t, build(t), server.URL, filepath.Join(t.TempDir(), "dir"))
	if status != 1 || strings.Contains(stderr, "\u009b") || !strings.Contains(stderr, `\u009b31mred.invalid`) {
		t.Errorf("status %d, errors %q, want status 1 and the escaped host", status, stderr)
	}
}

func TestCommandEscapesArgumentErrors(t *testing.T) {
	_, stderr, status := runCommand(t, build(t), "-\x1b[31mred", "https://example.com/repo", "dir")
	if status != 2 || strings.Contains(stderr, "\x1b") || !strings.Contains(stderr, `\x1b[31mred`) {
		t.Errorf("status %d, errors %q, want status 2 and the escaped option", status, stderr)
	}
}

func TestEscape(t *testing.T) {
	tests := []struct{ text, want string }{
		{`open "ไทย/é": file exists`, `open "ไทย/é": file exists`},
		{"\x1b]0;title\a", `\x1b]0;title\a`},
		{"one\ntwo", `one\ntwo`},
		{"right-to-left \u202e", `right-to-left \u202e`},
	}
	for _, tt := range tests {
		if got := escape(tt.text); got != tt.want {
			t.Errorf("escape(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestCommandStopsOnInterrupt(t *testing.T) {
	requested := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(requested)
		<-r.Context().Done()
	}))
	defer server.Close()

	cmd := exec.Command(build(t), server.URL, filepath.Join(t.TempDir(), "dir"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case <-requested:
	case err := <-exited:
		t.Fatalf("the command exited before its first request: %v", err)
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	// A process that the signal kills has the status -1.
	if err := <-exited; err == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Errorf("Wait() = %v, want exit status 1", err)
	}
}

// build builds the command and returns its path.
func build(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "repo-snapshot")
	if output, err := exec.Command("go", "build", "-o", path, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	return path
}

func runCommand(t *testing.T, command string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	cmd := exec.Command(command, args...)
	var output, errorOutput bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &errorOutput
	if err := cmd.Run(); err != nil && !errors.As(err, new(*exec.ExitError)) {
		t.Fatal(err)
	}
	return output.String(), errorOutput.String(), cmd.ProcessState.ExitCode()
}

// readFiles returns the mode and the content of each file under dir, except for the ones in .git.
func readFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if item.IsDir() {
			if item.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if item.Type() == fs.ModeSymlink {
			target, err := os.Readlink(path)
			files[name] = "link to " + target
			return err
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		files[name] = info.Mode().String() + " " + string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
