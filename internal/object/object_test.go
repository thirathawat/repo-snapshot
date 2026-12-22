package object

import (
	"strings"
	"testing"
)

func TestObjectHash(t *testing.T) {
	// The expected values come from "git hash-object --stdin".
	tests := []struct {
		name   string
		object Object
		want   string
	}{
		{"empty blob", Object{Type: Blob}, "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"},
		{"blob", Object{Type: Blob, Data: []byte("hello\n")}, "ce013625030ba8dba906f756967f9e9ca394464a"},
		{"empty tree", Object{Type: Tree}, "4b825dc642cb6eb9a060e54bf8d69288fbee4904"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.object.Hash().String(); got != tt.want {
				t.Errorf("Hash() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestParseHash(t *testing.T) {
	const want = "ce013625030ba8dba906f756967f9e9ca394464a"
	for _, text := range []string{want, strings.ToUpper(want)} {
		hash, err := ParseHash(text)
		if err != nil || hash.String() != want {
			t.Errorf("ParseHash(%q) = %s, %v, want %s", text, hash, err, want)
		}
	}
}

func TestParseHashRejectsInvalidText(t *testing.T) {
	for _, text := range []string{"", "main", "ce01362", strings.Repeat("g", 40), strings.Repeat("a", 39), strings.Repeat("a", 64)} {
		if hash, err := ParseHash(text); err == nil {
			t.Errorf("ParseHash(%q) = %s, want an error", text, hash)
		}
	}
}

func TestTagTarget(t *testing.T) {
	const want = "ce013625030ba8dba906f756967f9e9ca394464a"
	tag := Object{Type: Tag, Data: []byte("object " + want + "\ntype commit\ntag v1\n")}
	if got, err := tag.TagTarget(); err != nil || got.String() != want {
		t.Errorf("TagTarget() = %s, %v, want %s", got, err, want)
	}
}

func TestTagTargetRejectsCorruptTag(t *testing.T) {
	for _, data := range []string{"", "type commit\n", "object ce01362\ntype commit\n"} {
		tag := Object{Type: Tag, Data: []byte(data)}
		if got, err := tag.TagTarget(); err == nil {
			t.Errorf("TagTarget() of %q = %s, want an error", data, got)
		}
	}
}
