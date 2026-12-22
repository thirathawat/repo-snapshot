package gittest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunIgnoresRepositoryOfTheEnvironment(t *testing.T) {
	other := Init(t)
	Run(t, other, "commit", "--quiet", "--allow-empty", "--message=Other")
	want := Run(t, other, "for-each-ref")

	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	dir := Init(t)
	Run(t, dir, "commit", "--quiet", "--allow-empty", "--message=First")
	Run(t, dir, "tag", "v1")
	if got := Run(t, other, "for-each-ref"); got != want {
		t.Errorf("refs in the other repository = %q, want %q", got, want)
	}
}

func TestRunIgnoresUserConfiguration(t *testing.T) {
	config := t.TempDir()
	if err := os.Mkdir(filepath.Join(config, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(config, "git", "ignore"), "*.txt\n")
	t.Setenv("XDG_CONFIG_HOME", config)

	dir := Init(t)
	writeFile(t, filepath.Join(dir, "file.txt"), "content")
	if got := Run(t, dir, "status", "--porcelain"); got != "?? file.txt\n" {
		t.Errorf("status = %q, want the new file", got)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
