package object

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
)

// TreeEntry is a file or a directory in a tree.
type TreeEntry struct {
	// Mode has the type and the permissions of the file, in the format of a Unix file mode.
	Mode uint32
	Name string
	Hash Hash
}

// TreeEntries returns the entries of a tree. Their names can be unsafe to use as file names.
func (o Object) TreeEntries() ([]TreeEntry, error) {
	var entries []TreeEntry
	for rest := o.Data; len(rest) > 0; {
		// An entry is "<octal mode> <name>\x00<hash>".
		header, afterHeader, _ := bytes.Cut(rest, []byte{0})
		octalMode, name, hasName := bytes.Cut(header, []byte{' '})
		if !hasName || len(afterHeader) < len(Hash{}) {
			return nil, errors.New("the tree has a corrupt entry")
		}
		mode, err := strconv.ParseUint(string(octalMode), 8, 32)
		if err != nil {
			return nil, fmt.Errorf("the tree has an invalid mode %q", octalMode)
		}
		hash := Hash(afterHeader[:len(Hash{})])
		entries = append(entries, TreeEntry{Mode: uint32(mode), Name: string(name), Hash: hash})
		rest = afterHeader[len(hash):]
	}
	return entries, nil
}
