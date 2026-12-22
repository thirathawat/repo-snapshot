// Package object represents the objects that a Git repository stores: files, directories, commits and tags.
package object

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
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

// TagTarget returns the hash of the object that a tag names.
func (o Object) TagTarget() (Hash, error) {
	firstLine, _, _ := strings.Cut(string(o.Data), "\n")
	text, found := strings.CutPrefix(firstLine, "object ")
	if !found {
		return Hash{}, errors.New("the tag has no object")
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
