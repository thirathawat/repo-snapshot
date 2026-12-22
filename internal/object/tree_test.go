package object

import (
	"slices"
	"strings"
	"testing"
)

const hashBytes = "aaaaaaaaaaaaaaaaaaaa"

func TestTreeEntries(t *testing.T) {
	tree := Object{Type: Tree, Data: []byte("100644 a file\x00" + hashBytes + "40000 dir\x00" + hashBytes)}
	hash := Hash([]byte(hashBytes))
	want := []TreeEntry{{0o100644, "a file", hash}, {0o40000, "dir", hash}}
	if got, err := tree.TreeEntries(); err != nil || !slices.Equal(got, want) {
		t.Errorf("TreeEntries() = %v, %v, want %v", got, err, want)
	}
	if got, err := (Object{Type: Tree}).TreeEntries(); err != nil || len(got) != 0 {
		t.Errorf("TreeEntries() of an empty tree = %v, %v, want none", got, err)
	}
}

func TestTreeEntriesRejectsCorruptTree(t *testing.T) {
	for _, data := range []string{"100644", "100644 name", "100644\x00" + hashBytes, "100648 name\x00" + hashBytes, "100644 name\x00" + hashBytes[1:]} {
		tree := Object{Type: Tree, Data: []byte(data)}
		if got, err := tree.TreeEntries(); err == nil {
			t.Errorf("TreeEntries() of %q = %v, want an error", data, got)
		}
	}
}

func TestCommitTree(t *testing.T) {
	const want = "ce013625030ba8dba906f756967f9e9ca394464a"
	commit := Object{Type: Commit, Data: []byte("tree " + want + "\nauthor A <a@example.com> 0 +0000\n")}
	if got, err := commit.CommitTree(); err != nil || got.String() != want {
		t.Errorf("CommitTree() = %s, %v, want %s", got, err, want)
	}
}

func TestCommitTreeRejectsCorruptCommit(t *testing.T) {
	for _, data := range []string{"", "author A\n", "tree " + strings.Repeat("g", 40) + "\n"} {
		commit := Object{Type: Commit, Data: []byte(data)}
		if got, err := commit.CommitTree(); err == nil {
			t.Errorf("CommitTree() of %q = %s, want an error", data, got)
		}
	}
}
