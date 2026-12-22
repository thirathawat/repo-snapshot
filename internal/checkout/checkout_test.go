package checkout

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/thirathawat/repo-snapshot/internal/object"
)

func TestWrite(t *testing.T) {
	repo := repository{}
	tree := repo.tree(
		entry{0o100644, "file.txt", repo.blob("content")},
		entry{0o100755, "run.sh", repo.blob("#!/bin/sh")},
		entry{0o100664, "old-mode", repo.blob("old")},
		entry{0o100644, "empty", repo.blob("")},
		entry{0o120000, "link", repo.blob("dir/nested")},
		entry{0o120000, "outside", repo.blob("../elsewhere")},
		entry{0o160000, "module", object.Hash{1}},
		entry{0o40000, "dir", repo.tree(
			entry{0o100644, "nested", repo.blob("nested content")},
			entry{0o160000, "module", object.Hash{2}},
		)},
	)
	commit := repo.commit(tree)
	t.Chdir(t.TempDir())

	tests := []struct {
		name string
		dir  string
	}{
		{"new directory", filepath.Join(t.TempDir(), "a", "b")},
		{"empty directory", t.TempDir()},
		{"current directory", "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			submodules, err := Write(t.Context(), repo, commit, tt.dir)
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{"module", "dir/module"}; !slices.Equal(submodules, want) {
				t.Errorf("Write() submodules = %q, want %q", submodules, want)
			}
			want := map[string]string{
				"file.txt":   "-rw content",
				"run.sh":     "-rwx #!/bin/sh",
				"old-mode":   "-rw old",
				"empty":      "-rw ",
				"link":       "L dir/nested",
				"outside":    "L ../elsewhere",
				"module":     "d",
				"dir":        "d",
				"dir/nested": "-rw nested content",
				"dir/module": "d",
			}
			if got := readFiles(t, tt.dir); !maps.Equal(got, want) {
				t.Errorf("Write() wrote %q, want %q", got, want)
			}
		})
	}
}

func TestWriteRejectsUnsafeTree(t *testing.T) {
	repo := repository{}
	blob := repo.blob("content")
	tests := []struct {
		name string
		tree object.Hash
	}{
		{"empty name", repo.tree(entry{0o100644, "", blob})},
		{"current directory", repo.tree(entry{0o100644, ".", blob})},
		{"parent directory", repo.tree(entry{0o40000, "..", repo.tree(entry{0o100644, "file", blob})})},
		{"path", repo.tree(entry{0o100644, "a/file", blob})},
		{"absolute path", repo.tree(entry{0o100644, "/file", blob})},
		{"path through a link", repo.tree(entry{0o120000, "a", repo.blob("..")}, entry{0o40000, "a", repo.tree(entry{0o100644, "file", blob})})},
		{"file through a link", repo.tree(entry{0o120000, "a", repo.blob("../file")}, entry{0o100644, "a", blob})},
		{"file twice", repo.tree(entry{0o100644, "a", blob}, entry{0o100644, "a", blob})},
		{".git", repo.tree(entry{0o40000, ".git", repo.tree(entry{0o100644, "config", blob})})},
		{".git in another case", repo.tree(entry{0o100644, ".GiT", blob})},
		{".git with a character that HFS+ ignores", repo.tree(entry{0o100644, ".g\u200cit", blob})},
		{".git with a default-ignorable character", repo.tree(entry{0o100644, ".g\ufe0fit", blob})},
		{".git with a dot at the end, which exFAT removes", repo.tree(entry{0o100644, ".git.", blob})},
		{".git with a dot that exFAT encodes", repo.tree(entry{0o100644, "\uf029git", blob})},
		{".git with an end that exFAT encodes", repo.tree(entry{0o100644, ".git\uf000more", blob})},
		{"parent directory that exFAT encodes", repo.tree(entry{0o100644, "\uf029\uf029", blob})},
		{".git in a directory", repo.tree(entry{0o40000, "dir", repo.tree(entry{0o100644, ".git", blob})})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parent := t.TempDir()
			if _, err := Write(t.Context(), repo, repo.commit(tt.tree), filepath.Join(parent, "dir")); err == nil {
				t.Error("Write() succeeded, want an error")
			}
			if files := readFiles(t, parent); len(files) > 0 {
				t.Errorf("Write() left %q, want nothing", files)
			}
		})
	}
}

func TestWriteLeavesNothingAfterError(t *testing.T) {
	repo := repository{}
	file := entry{0o100644, "file", repo.blob("content")}
	dir := entry{0o40000, "dir", repo.tree(file)}
	tests := []struct {
		name   string
		commit object.Hash
	}{
		{"missing commit", object.Hash{1}},
		{"corrupt commit", repo.add(object.Commit, "author A\n")},
		{"missing file", repo.commit(repo.tree(file, dir, entry{0o100644, "missing", object.Hash{1}}))},
		{"missing link", repo.commit(repo.tree(file, dir, entry{0o120000, "missing", object.Hash{1}}))},
		{"missing directory", repo.commit(repo.tree(file, dir, entry{0o40000, "missing", object.Hash{1}}))},
		{"corrupt directory", repo.commit(repo.tree(file, dir, entry{0o40000, "corrupt", repo.add(object.Tree, "x")}))},
		{"directory that is a file", repo.commit(repo.tree(file, dir, entry{0o40000, "wrong", repo.blob("content")}))},
		{"unknown mode", repo.commit(repo.tree(file, dir, entry{0o060000, "device", repo.blob("")}))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parent := t.TempDir()
			if _, err := Write(t.Context(), repo, tt.commit, filepath.Join(parent, "a", "b")); err == nil {
				t.Error("Write() to a new directory succeeded, want an error")
			}
			if files := readFiles(t, parent); len(files) > 0 {
				t.Errorf("Write() left %q, want nothing", files)
			}
			if _, err := Write(t.Context(), repo, tt.commit, parent); err == nil {
				t.Error("Write() to an empty directory succeeded, want an error")
			}
			if files := readFiles(t, parent); len(files) > 0 {
				t.Errorf("Write() left %q in the empty directory, want nothing", files)
			}
		})
	}
}

func TestWriteKeepsExistingFiles(t *testing.T) {
	repo := repository{}
	commit := repo.commit(repo.tree(entry{0o100644, "file", repo.blob("new")}))
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{dir, path} {
		if _, err := Write(t.Context(), repo, commit, target); err == nil {
			t.Errorf("Write() to %s succeeded, want an error", target)
		}
		if err := CheckEmpty(target); err == nil {
			t.Errorf("CheckEmpty(%s) succeeded, want an error", target)
		}
	}
	if got, want := readFiles(t, dir), map[string]string{"file": "-rw old"}; !maps.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestWriteUsesOneMeaningOfPath(t *testing.T) {
	repo := repository{}
	failing := repo.commit(repo.tree(entry{0o100644, "file", repo.blob("new")}, entry{0o100644, "missing", object.Hash{1}}))
	parent := t.TempDir()
	for _, dir := range []string{"existing", "other/dir"} {
		if err := os.MkdirAll(filepath.Join(parent, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(parent, "existing", "file"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other/dir", filepath.Join(parent, "link")); err != nil {
		t.Fatal(err)
	}
	want := readFiles(t, parent)

	for _, dir := range []string{"new/../existing", "link/../existing", "new/../another", "link/../another"} {
		if _, err := Write(t.Context(), repo, failing, parent+"/"+dir); err == nil {
			t.Errorf("Write() to %s succeeded, want an error", dir)
		}
		if got := readFiles(t, parent); !maps.Equal(got, want) {
			t.Fatalf("after Write() to %s, files = %q, want %q", dir, got, want)
		}
	}
	for _, dir := range []string{"new/../existing", "link/../existing"} {
		if err := CheckEmpty(parent + "/" + dir); err == nil {
			t.Errorf("CheckEmpty(%s) succeeded, want an error", dir)
		}
	}
}

func TestWriteLeavesNothingAfterErrorInCreatingDirectory(t *testing.T) {
	parent := t.TempDir()
	tooLong := strings.Repeat("a", 300)
	if _, err := Write(t.Context(), repository{}, object.Hash{1}, filepath.Join(parent, "new", tooLong)); err == nil {
		t.Error("Write() succeeded, want an error")
	}
	if files := readFiles(t, parent); len(files) > 0 {
		t.Errorf("Write() left %q, want nothing", files)
	}
}

func TestCleanUpKeepsFilesOfOthers(t *testing.T) {
	parent := t.TempDir()
	missing := filepath.Join(parent, "a")
	for _, dir := range []string{"a/b/c/nested", "a/other"} {
		if err := os.MkdirAll(filepath.Join(parent, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := cleanUp(filepath.Join(missing, "b", "c"), missing); err != nil {
		t.Error(err)
	}
	if got, want := readFiles(t, parent), map[string]string{"a": "d", "a/other": "d"}; !maps.Equal(got, want) {
		t.Errorf("after cleanUp(), files = %q, want %q", got, want)
	}
}

func TestCleanUpKeepsFileInPlaceOfDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "a")
	if err := os.Mkdir(missing, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(missing, "b")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cleanUp(filepath.Join(file, "c"), missing); err == nil {
		t.Error("cleanUp() of a directory below a file succeeded, want an error")
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("after cleanUp(), the file is gone: %v", err)
	}
}

func TestCleanUpReportsDirectoryThatStays(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "a")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(parent, 0o755); err != nil {
			t.Error(err)
		}
	}()
	if err := cleanUp(dir, dir); err == nil {
		t.Error("cleanUp() succeeded, want an error")
	}
}

func TestWriteLimitsDepth(t *testing.T) {
	repo := repository{}
	writer := &writer{objects: repo}
	dir := strings.Repeat("d/", maxDepth-1) + "d"
	if err := writer.writeTree(t.Context(), repo.tree(), dir); err != nil {
		t.Errorf("writeTree() at depth %d: %v", maxDepth, err)
	}
	if err := writer.writeTree(t.Context(), repo.tree(), dir+"/d"); err == nil {
		t.Errorf("writeTree() at depth %d succeeded, want an error", maxDepth+1)
	}
}

func TestCheckEmptyRejectsEmptyPath(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := CheckEmpty(""); err == nil {
		t.Error("CheckEmpty(\"\") succeeded, want an error")
	}
}

func TestWriteStopsWhenCanceled(t *testing.T) {
	repo := repository{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name string
		tree object.Hash
	}{
		{"file", repo.tree(entry{0o100644, "file", repo.blob("content")})},
		{"no files", repo.tree()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := Write(ctx, repo, repo.commit(tt.tree), dir); !errors.Is(err, context.Canceled) {
				t.Errorf("Write() error = %v, want %v", err, context.Canceled)
			}
			if files := readFiles(t, dir); len(files) > 0 {
				t.Errorf("Write() left %q, want nothing", files)
			}
		})
	}
}

// repository has the objects of a test repository.
type repository map[object.Hash]object.Object

type entry struct {
	mode uint32
	name string
	hash object.Hash
}

func (r repository) add(objectType object.Type, data string) object.Hash {
	added := object.Object{Type: objectType, Data: []byte(data)}
	r[added.Hash()] = added
	return added.Hash()
}

func (r repository) blob(content string) object.Hash {
	return r.add(object.Blob, content)
}

func (r repository) tree(entries ...entry) object.Hash {
	var data strings.Builder
	for _, entry := range entries {
		fmt.Fprintf(&data, "%o %s\x00%s", entry.mode, entry.name, entry.hash[:])
	}
	return r.add(object.Tree, data.String())
}

func (r repository) commit(tree object.Hash) object.Hash {
	return r.add(object.Commit, "tree "+tree.String()+"\n")
}

// readFiles returns the type, the owner's permissions and the content of everything under dir.
func readFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, item fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		path := filepath.Join(dir, name)
		switch {
		case item.IsDir():
			files[name] = "d"
			return nil
		case item.Type() == fs.ModeSymlink:
			target, err := os.Readlink(path)
			files[name] = "L " + target
			return err
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		permissions := strings.ReplaceAll(info.Mode().String()[:4], "--", "-")
		files[name] = strings.TrimRight(permissions, "-") + " " + string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
