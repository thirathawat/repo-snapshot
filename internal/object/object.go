// Package object represents the objects that a Git repository stores: files, directories, commits and tags.
package object

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
)

// Type is the type of an object, as Git names it.
type Type string

// The types of objects.
const (
	Commit Type = "commit"
	Tree   Type = "tree"
	Blob   Type = "blob"
	Tag    Type = "tag"
)

// Object is an object with its data in Git's format for the type.
type Object struct {
	Type Type
	Data []byte
}

// Hash returns the hash that identifies the object.
func (o Object) Hash() Hash {
	digest := sha1.New()
	digest.Write(fmt.Appendf(nil, "%s %d\x00", o.Type, len(o.Data)))
	digest.Write(o.Data)
	return Hash(digest.Sum(nil))
}

// CommitTree returns the hash of the tree that holds the files of a commit.
func (o Object) CommitTree() (Hash, error) {
	return o.firstReference("tree")
}

// TagTarget returns the hash of the object that a tag names.
func (o Object) TagTarget() (Hash, error) {
	return o.firstReference("object")
}

// firstReference returns the hash on the first line, which must have the given key.
func (o Object) firstReference(key string) (Hash, error) {
	firstLine, _, _ := strings.Cut(string(o.Data), "\n")
	text, found := strings.CutPrefix(firstLine, key+" ")
	if !found {
		return Hash{}, fmt.Errorf("the %s doesn't start with its %s", o.Type, key)
	}
	return ParseHash(text)
}

// Hash is the SHA-1 hash that identifies an object.
type Hash [sha1.Size]byte

// ParseHash parses a hash of 40 hexadecimal digits.
func ParseHash(text string) (Hash, error) {
	decoded, err := hex.DecodeString(text)
	if err != nil || len(decoded) != sha1.Size {
		return Hash{}, fmt.Errorf("invalid object hash %q", text)
	}
	return Hash(decoded), nil
}

// String returns the hash as 40 hexadecimal digits.
func (h Hash) String() string {
	return hex.EncodeToString(h[:])
}
