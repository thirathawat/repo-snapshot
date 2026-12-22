// Package gittest builds test repositories with the git command.
package gittest

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Init creates an empty repository, with main as its first branch, and returns its directory.
func Init(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	Run(t, dir, "init", "--quiet", "--initial-branch=main", "--object-format=sha1")
	return dir
}

// Run runs git in dir and returns its standard output. It ignores the user's configuration and the GIT_*
// variables of the environment, and gives commits a fixed author and date.
func Run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(environWithoutGit(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "XDG_CONFIG_HOME="+os.DevNull,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return string(output)
}

// environWithoutGit returns the environment without the variables that can point git at another repository.
func environWithoutGit() []string {
	return slices.DeleteFunc(os.Environ(), func(variable string) bool {
		return strings.HasPrefix(variable, "GIT_")
	})
}
