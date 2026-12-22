// Package checkout writes the files of a commit to a directory.
package checkout

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/thirathawat/repo-snapshot/internal/object"
)

// The types of files in the mode of a tree entry.
const (
	fileTypeMask  = 0o170000
	directoryType = 0o040000
	regularType   = 0o100000
	symlinkType   = 0o120000
	submoduleType = 0o160000
)

// ownerExecute is the only permission that Git keeps for a file.
const ownerExecute = 0o100

// maxDepth is the number of nested directories that git allows by default.
const maxDepth = 2048

// CheckEmpty returns an error unless dir is an empty directory or doesn't exist.
func CheckEmpty(dir string) error {
	if dir == "" {
		return errors.New("the name of the directory is empty")
	}
	entries, err := os.ReadDir(filepath.Clean(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s isn't empty", dir)
	}
	return nil
}

// Write writes the files of a commit to dir, which must be empty or not exist. It returns the paths of submodules,
// which it writes as empty directories. If it fails, it empties dir again and removes the directories that it created.
//
// It creates symbolic links with any target but never writes through them, so every file ends up under dir.
func Write(ctx context.Context, objects map[object.Hash]object.Object, commit object.Hash, dir string) (submodules []string, err error) {
	if err := CheckEmpty(dir); err != nil {
		return nil, err
	}
	// MkdirAll would also create a directory that a later ".." leaves again.
	dir = filepath.Clean(dir)
	missing := firstMissing(dir)
	submodules, err = writeInto(ctx, objects, commit, dir)
	if err != nil {
		return nil, errors.Join(err, cleanUp(dir, missing))
	}
	return submodules, nil
}

// firstMissing returns the first directory on the way to dir that doesn't exist, or "" if they all exist. The path
// must be clean.
func firstMissing(dir string) string {
	missing := ""
	for current := dir; ; current = filepath.Dir(current) {
		if _, err := os.Lstat(current); !errors.Is(err, fs.ErrNotExist) {
			return missing
		}
		missing = current
	}
}

// cleanUp removes everything in dir, which was empty. It then removes dir and the directories above it, up to
// missing, which didn't exist before. It keeps the ones that another program has written to in the meantime. If
// missing is "", dir existed and stays.
func cleanUp(dir, missing string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	for _, entry := range entries {
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, entry.Name())))
	}
	if missing == "" {
		return err
	}
	for current := dir; ; current = filepath.Dir(current) {
		// Creating the directories can have failed before this one.
		if info, statErr := os.Lstat(current); statErr == nil && info.IsDir() {
			removeErr := os.Remove(current)
			if isInUse := errors.Is(removeErr, fs.ErrExist); isInUse && current != dir {
				return err
			}
			if removeErr != nil {
				return errors.Join(err, removeErr)
			}
		}
		if current == missing {
			return err
		}
	}
}

// writeInto creates dir if necessary and writes the files into it.
func writeInto(ctx context.Context, objects map[object.Hash]object.Object, commit object.Hash, dir string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	writer := &writer{objects: objects, root: root}
	err = writer.writeCommit(ctx, commit)
	return writer.submodules, errors.Join(err, root.Close())
}

// writer writes the files of one commit under root.
type writer struct {
	objects    map[object.Hash]object.Object
	root       *os.Root
	submodules []string
}

func (w *writer) writeCommit(ctx context.Context, hash object.Hash) error {
	commit, err := w.find(hash, object.Commit)
	if err != nil {
		return err
	}
	tree, err := commit.CommitTree()
	if err != nil {
		return fmt.Errorf("read commit %s: %w", hash, err)
	}
	return w.writeTree(ctx, tree, ".")
}

// writeTree writes the entries of a tree into dir, which exists.
func (w *writer) writeTree(ctx context.Context, hash object.Hash, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.Count(dir, "/") >= maxDepth {
		return fmt.Errorf("the repository has more than %d nested directories", maxDepth)
	}
	tree, err := w.find(hash, object.Tree)
	if err != nil {
		return err
	}
	entries, err := tree.TreeEntries()
	if err != nil {
		return fmt.Errorf("read directory %q: %w", dir, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !isSafeName(entry.Name) {
			return fmt.Errorf("directory %q has a file with the unsafe name %q", dir, entry.Name)
		}
		name := path.Join(dir, entry.Name)
		err := w.writeEntry(ctx, entry, name)
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("two files have the name %q on this file system", name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) writeEntry(ctx context.Context, entry object.TreeEntry, name string) error {
	switch entry.Mode & fileTypeMask {
	case directoryType:
		if err := w.root.Mkdir(name, 0o777); err != nil {
			return err
		}
		return w.writeTree(ctx, entry.Hash, name)
	case regularType:
		permissions := fs.FileMode(0o666)
		if entry.Mode&ownerExecute != 0 {
			permissions = 0o777
		}
		return w.writeFile(entry.Hash, name, permissions)
	case symlinkType:
		target, err := w.find(entry.Hash, object.Blob)
		if err != nil {
			return err
		}
		return w.root.Symlink(string(target.Data), name)
	case submoduleType:
		w.submodules = append(w.submodules, name)
		return w.root.Mkdir(name, 0o777)
	default:
		return fmt.Errorf("%q has the unsupported mode %o", name, entry.Mode)
	}
}

func (w *writer) writeFile(hash object.Hash, name string, permissions fs.FileMode) error {
	blob, err := w.find(hash, object.Blob)
	if err != nil {
		return err
	}
	// O_EXCL keeps an earlier entry with the same name, such as a link, from redirecting this one.
	file, err := w.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, permissions)
	if err != nil {
		return err
	}
	_, err = file.Write(blob.Data)
	return errors.Join(err, file.Close())
}

func (w *writer) find(hash object.Hash, want object.Type) (object.Object, error) {
	found, ok := w.objects[hash]
	if !ok {
		return object.Object{}, fmt.Errorf("the server didn't send %s %s", want, hash)
	}
	if found.Type != want {
		return object.Object{}, fmt.Errorf("object %s is a %s, want a %s", hash, found.Type, want)
	}
	return found, nil
}

// isSafeName reports whether name is a plain file name that no file system turns into ".git", "." or "..".
func isSafeName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") || strings.ContainsFunc(name, isEncodedByMacOS) {
		return false
	}
	// Some file systems ignore invisible characters, and some remove dots at the end.
	visible := strings.Map(func(char rune) rune {
		if unicode.In(char, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) {
			return -1
		}
		return char
	}, name)
	return !strings.EqualFold(strings.TrimRight(visible, "."), ".git")
}

// isEncodedByMacOS reports whether char is one that macOS stores on exFAT disks in place of a character that exFAT
// doesn't allow there. For example, U+F029 becomes a dot, and U+F000 ends the name.
func isEncodedByMacOS(char rune) bool {
	return char >= 0xf000 && char <= 0xf02a
}
