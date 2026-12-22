package packfile

import (
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/thirathawat/repo-snapshot/internal/object"
)

func TestReadResolvesDeltas(t *testing.T) {
	base := object.Object{Type: object.Blob, Data: []byte("hello")}
	middle := object.Object{Type: object.Blob, Data: []byte("hello!")}
	baseEntry := entry(3, 5, "hello")
	// The first delta turns "hello" into "hello!", and the second turns that into "hell".
	addMark := "\x05\x06\x90\x05\x01!"
	cutEnd := "\x06\x04\x90\x04"
	addMarkEntry := offsetEntry(len(baseEntry), addMark)

	tests := []struct {
		name string
		pack []byte
	}{
		{"by offset", buildPack(baseEntry, addMarkEntry, offsetEntry(len(addMarkEntry), cutEnd))},
		{"by hash", buildPack(baseEntry, hashEntry(base.Hash(), addMark), hashEntry(middle.Hash(), cutEnd))},
		{"by hash before the base", buildPack(hashEntry(middle.Hash(), cutEnd), hashEntry(base.Hash(), addMark), baseEntry)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects, err := Read(tt.pack)
			if err != nil {
				t.Fatal(err)
			}
			if len(objects) != 3 {
				t.Errorf("Read() returned %d objects, want 3", len(objects))
			}
			for _, content := range []string{"hello", "hello!", "hell"} {
				want := object.Object{Type: object.Blob, Data: []byte(content)}
				if got := objects[want.Hash()]; got.Type != want.Type || string(got.Data) != content {
					t.Errorf("object for %q = %q with data %q, want %q with data %q", content, got.Type, got.Data, want.Type, want.Data)
				}
			}
		})
	}
}

func TestReadKeepsTypeOfBase(t *testing.T) {
	base := entry(2, 5, "hello")
	objects, err := Read(buildPack(base, offsetEntry(len(base), "\x05\x06\x90\x05\x01!")))
	if err != nil {
		t.Fatal(err)
	}
	want := object.Object{Type: object.Tree, Data: []byte("hello!")}
	if got := objects[want.Hash()]; got.Type != want.Type || string(got.Data) != string(want.Data) {
		t.Errorf("object = %q with data %q, want %q with data %q", got.Type, got.Data, want.Type, want.Data)
	}
}

func TestReadRejectsInvalidDelta(t *testing.T) {
	base := entry(3, 5, "hello")
	const delta = "\x05\x04\x90\x04"
	tests := []struct {
		name  string
		delta []byte
	}{
		{"corrupt delta", offsetEntry(len(base), "\x05\x04\x91\x02\x04")},
		{"delta that ends early", offsetEntry(len(base), "\x05\x04\x90")},
		{"base by hash", hashEntry(object.Hash{1}, delta)},
		{"base by offset between entries", offsetEntry(len(base)-1, delta)},
		{"base by offset before the pack", offsetEntry(1000, delta)},
		{"base by offset of the delta itself", offsetEntry(0, delta)},
		{"base by offset that has no end", []byte{offsetDelta<<4 | 4, 0xff}},
		// The distance is len(base) + 1<<64, which overflow would turn into the offset of the base.
		{"base by offset that doesn't fit in 64 bits", slices.Concat([]byte("\x64\x80\xfe\xfe\xfe\xfe\xfe\xfe\xfe\xff"), []byte{byte(len(base))}, deflate(delta))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects, err := Read(buildPack(base, tt.delta))
			if err == nil {
				t.Errorf("Read() = %v, want an error", objects)
			}
			if errors.Is(err, io.EOF) {
				t.Errorf("Read() error = %q, which hides that the pack is corrupt", err)
			}
		})
	}
}

func TestApplyDelta(t *testing.T) {
	large := strings.Repeat("0123456789abcdef", 0x2000) // 0x20000 bytes
	size := func(n int) string { return string(binary.AppendUvarint(nil, uint64(n))) }
	tests := []struct {
		name  string
		base  string
		delta string
		want  string
	}{
		{"empty result", "hello", "\x05\x00", ""},
		{"insert", "", "\x00\x03\x03abc", "abc"},
		{"copy from the start", "hello", "\x05\x04\x90\x04", "hell"},
		{"copy from an offset", "hello", "\x05\x03\x91\x02\x03", "llo"},
		{"copy and insert", "hello", "\x05\x08\x90\x05\x03abc", "helloabc"},
		{"copy with every byte of the offset", large, size(len(large)) + "\x01\x97\x01\x00\x01\x01", large[0x10001:0x10002]},
		{"copy with 2 bytes of the size", large, size(len(large)) + size(0x1001) + "\xb0\x01\x10", large[:0x1001]},
		{"copy with 3 bytes of the size", large, size(len(large)) + size(0x10001) + "\xf0\x01\x00\x01", large[:0x10001]},
		{"copy with size 0, which means 0x10000", large, size(len(large)) + size(0x10000) + "\x80", large[:0x10000]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := applyDelta([]byte(tt.base), []byte(tt.delta))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("applyDelta() = %d bytes %.20q, want %d bytes %.20q", len(got), got, len(tt.want), tt.want)
			}
		})
	}
}

func TestApplyDeltaRejectsCorruptDelta(t *testing.T) {
	tests := []struct {
		name  string
		delta string
	}{
		{"empty", ""},
		{"no result size", "\x05"},
		{"different base size", "\x04\x04\x90\x04"},
		{"instruction 0", "\x05\x00\x00"},
		{"insert ends early", "\x05\x03\x03ab"},
		{"copy without its size", "\x05\x03\x90"},
		{"copy past the end of the base", "\x05\x04\x91\x02\x04"},
		{"copy from past the end of the base", "\x05\x01\x91\x06\x01"},
		{"result is too short", "\x05\x05\x90\x04"},
		{"result is too long", "\x05\x03\x90\x04"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result, err := applyDelta([]byte("hello"), []byte(tt.delta)); err == nil {
				t.Errorf("applyDelta() = %q, want an error", result)
			}
		})
	}
}

// FuzzRead checks that no input makes Read panic. It adds the checksum, which random input never matches.
func FuzzRead(f *testing.F) {
	base := entry(3, 5, "hello")
	f.Add(header(1), base)
	f.Add(header(2), append(base[:len(base):len(base)], offsetEntry(len(base), "\x05\x06\x90\x05\x01!")...))
	f.Fuzz(func(_ *testing.T, header, entries []byte) {
		Read(seal(header, entries)) //nolint:errcheck // Only a panic matters here.
	})
}

// offsetEntry returns a delta whose base starts distance bytes before it. The delta must be shorter than 16 bytes.
func offsetEntry(distance int, delta string) []byte {
	encoded := []byte{byte(distance & 0x7f)}
	for distance >>= 7; distance > 0; distance >>= 7 {
		distance--
		encoded = append([]byte{byte(distance&0x7f) | 0x80}, encoded...)
	}
	return append(append([]byte{offsetDelta<<4 | byte(len(delta))}, encoded...), deflate(delta)...)
}

// hashEntry returns a delta for the object with a hash. The delta must be shorter than 16 bytes.
func hashEntry(base object.Hash, delta string) []byte {
	return append(append([]byte{hashDelta<<4 | byte(len(delta))}, base[:]...), deflate(delta)...)
}
