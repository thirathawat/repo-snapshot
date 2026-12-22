package packfile

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thirathawat/repo-snapshot/internal/gittest"
	"github.com/thirathawat/repo-snapshot/internal/object"
)

func TestReadPackWrittenByGit(t *testing.T) {
	dir := gittest.Init(t)
	largeContent := strings.Repeat("a line of a large file\n", 10_000)
	writeFile(t, dir, "empty.txt", "")
	for version := range 5 {
		writeFile(t, dir, "large.txt", fmt.Sprintf("%sversion %d\n%s", largeContent, version, largeContent))
		gittest.Run(t, dir, "add", ".")
		gittest.Run(t, dir, "commit", "--quiet", fmt.Sprintf("--message=Version %d", version))
	}
	gittest.Run(t, dir, "tag", "--annotate", "--message=Release", "v1")
	want := storedObjects(t, dir)

	tests := []struct {
		name    string
		options []string
	}{
		{"without deltas", []string{"--window=0"}},
		{"deltas by offset", []string{"--delta-base-offset"}},
		{"deltas by hash", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects, err := Read(packAll(t, dir, tt.options...))
			if err != nil {
				t.Fatal(err)
			}
			if len(objects) != len(want) {
				t.Errorf("Read() returned %d objects, want %d", len(objects), len(want))
			}
			for hash, want := range want {
				if got := objects[hash]; got.Type != want.Type || !bytes.Equal(got.Data, want.Data) {
					t.Errorf("object %s = %q with %d bytes, want %q with %d bytes", hash, got.Type, len(got.Data), want.Type, len(want.Data))
				}
			}
		})
	}
}

func TestReadEmptyPack(t *testing.T) {
	objects, err := Read(buildPack())
	if err != nil || len(objects) != 0 {
		t.Errorf("Read(empty pack) = %v, %v, want no objects", objects, err)
	}
}

func TestReadRejectsCorruptPack(t *testing.T) {
	blob := entry(3, 5, "hello")
	wrongChecksum := buildPack(blob)
	wrongChecksum[len(wrongChecksum)-1]++
	tests := []struct {
		name string
		pack []byte
	}{
		{"empty", nil},
		{"shorter than a header and a checksum", []byte("PACK\x00\x00\x00\x02")},
		{"wrong signature", seal([]byte("KCAP\x00\x00\x00\x02\x00\x00\x00\x00"))},
		{"unsupported version", seal([]byte("PACK\x00\x00\x00\x04\x00\x00\x00\x00"))},
		{"wrong checksum", wrongChecksum},
		{"fewer entries than the header says", seal(header(2), blob)},
		{"data after the last entry", seal(header(1), blob, []byte("more"))},
		{"invalid type", buildPack(entry(5, 5, "hello"))},
		{"size is too small", buildPack(entry(3, 4, "hello"))},
		{"size is too large", buildPack(entry(3, 6, "hello"))},
		{"size doesn't fit in 63 bits", buildPack(append([]byte{0xbf, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x7f}, deflate("")...))},
		{"size has no end", buildPack([]byte{0xb5})},
		{"data isn't compressed", buildPack([]byte("\x35hello"))},
		{"compressed data ends early", buildPack(blob[:len(blob)-5])},
		{"compressed data has a wrong checksum", buildPack(append(blob[:len(blob)-1:len(blob)-1], blob[len(blob)-1]+1))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects, err := Read(tt.pack)
			if err == nil {
				t.Errorf("Read() = %v, want an error", objects)
			}
			if errors.Is(err, io.EOF) {
				t.Errorf("Read() error = %q, which hides that the pack is corrupt", err)
			}
		})
	}
}

// packAll returns a pack with every object of the repository in dir.
func packAll(t *testing.T, dir string, options ...string) []byte {
	t.Helper()
	args := append([]string{"pack-objects", "--quiet", "--stdout", "--all"}, options...)
	return []byte(gittest.Run(t, dir, args...))
}

// storedObjects returns the objects that git reads from the repository in dir.
func storedObjects(t *testing.T, dir string) map[object.Hash]object.Object {
	t.Helper()
	objects := map[object.Hash]object.Object{}
	for name := range strings.FieldsSeq(gittest.Run(t, dir, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)")) {
		hash, err := object.ParseHash(name)
		if err != nil {
			t.Fatal(err)
		}
		objectType := strings.TrimSpace(gittest.Run(t, dir, "cat-file", "-t", name))
		data := gittest.Run(t, dir, "cat-file", objectType, name)
		objects[hash] = object.Object{Type: object.Type(objectType), Data: []byte(data)}
	}
	return objects
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// buildPack returns a valid pack around entries, which can be invalid.
func buildPack(entries ...[]byte) []byte {
	return seal(append([][]byte{header(len(entries))}, entries...)...)
}

func header(entryCount int) []byte {
	return binary.BigEndian.AppendUint32([]byte("PACK\x00\x00\x00\x02"), uint32(entryCount))
}

// seal joins the parts of a pack and adds the checksum.
func seal(parts ...[]byte) []byte {
	pack := bytes.Join(parts, nil)
	checksum := sha1.Sum(pack)
	return append(pack, checksum[:]...)
}

// entry returns a pack entry with a size below 16, which fits in the first byte.
func entry(typeNumber, size byte, data string) []byte {
	return append([]byte{typeNumber<<4 | size}, deflate(data)...)
}

func deflate(data string) []byte {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	writer.Write([]byte(data)) //nolint:errcheck // Writing to a bytes.Buffer never fails.
	writer.Close()             //nolint:errcheck // Writing to a bytes.Buffer never fails.
	return compressed.Bytes()
}
