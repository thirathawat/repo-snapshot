// Package packfile reads the objects in a Git packfile.
//
// It follows the format that https://git-scm.com/docs/gitformat-pack describes.
package packfile

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/thirathawat/repo-snapshot/internal/object"
)

const (
	signature  = "PACK"
	version    = 2
	headerSize = 12
	// sizeBitsInFirstByte is the number of bits of an entry's size that share a byte with the entry's type.
	sizeBitsInFirstByte = 4
)

// objectTypes has the type of object for each type of entry that holds one.
var objectTypes = map[byte]object.Type{
	1: object.Commit,
	2: object.Tree,
	3: object.Blob,
	4: object.Tag,
}

// The types of entries that hold a delta. They differ in how they name the delta's base.
const (
	offsetDelta = 6
	hashDelta   = 7
)

// Read returns the objects in a pack, including the ones that it stores as deltas. The base of each delta must be in
// the same pack. Read supports version 2 of the format, with SHA-1 hashes.
func Read(pack []byte) (map[object.Hash]object.Object, error) {
	if len(pack) < headerSize+sha1.Size || string(pack[:len(signature)]) != signature {
		return nil, errors.New("not a packfile")
	}
	if got := binary.BigEndian.Uint32(pack[4:]); got != version {
		return nil, fmt.Errorf("unsupported packfile version %d", got)
	}
	entryCount := binary.BigEndian.Uint32(pack[8:])
	content, checksum := pack[:len(pack)-sha1.Size], pack[len(pack)-sha1.Size:]
	if sha1.Sum(content) != [sha1.Size]byte(checksum) {
		return nil, errors.New("corrupt packfile: the checksum doesn't match")
	}

	entries := packEntries{deltasByOffset: map[int][]delta{}, deltasByHash: map[object.Hash][]delta{}}
	reader := bytes.NewReader(content[headerSize:])
	for range entryCount {
		offset := len(content) - reader.Len()
		if err := entries.readEntry(reader, offset); err != nil {
			return nil, fmt.Errorf("corrupt packfile: read the entry at byte %d: %w", offset, unexpectedEOF(err))
		}
	}
	if reader.Len() > 0 {
		return nil, errors.New("corrupt packfile: data after the last entry")
	}
	objects, err := resolveDeltas(entries)
	if err != nil {
		return nil, fmt.Errorf("corrupt packfile: %w", err)
	}
	return objects, nil
}

// packEntries has the entries of a pack, with the deltas grouped by their base.
type packEntries struct {
	objects        []packedObject
	deltasByOffset map[int][]delta
	deltasByHash   map[object.Hash][]delta
}

// packedObject is an object with the offset in the pack where its entry starts.
type packedObject struct {
	offset int
	object.Object
}

// readEntry reads the entry that starts at offset.
func (e *packEntries) readEntry(reader *bytes.Reader, offset int) error {
	typeNumber, size, err := readEntryHeader(reader)
	if err != nil {
		return err
	}
	switch typeNumber {
	case offsetDelta:
		distance, err := readBaseDistance(reader, offset)
		if err != nil {
			return err
		}
		data, err := inflate(reader, size)
		if err != nil {
			return err
		}
		baseOffset := offset - distance
		e.deltasByOffset[baseOffset] = append(e.deltasByOffset[baseOffset], delta{offset, data})
	case hashDelta:
		var baseHash object.Hash
		if _, err := io.ReadFull(reader, baseHash[:]); err != nil {
			return err
		}
		data, err := inflate(reader, size)
		if err != nil {
			return err
		}
		e.deltasByHash[baseHash] = append(e.deltasByHash[baseHash], delta{offset, data})
	default:
		objectType, ok := objectTypes[typeNumber]
		if !ok {
			return fmt.Errorf("invalid type %d", typeNumber)
		}
		data, err := inflate(reader, size)
		if err != nil {
			return err
		}
		e.objects = append(e.objects, packedObject{offset, object.Object{Type: objectType, Data: data}})
	}
	return nil
}

// readEntryHeader reads the type of an entry and the size of its data after decompression.
func readEntryHeader(reader *bytes.Reader) (typeNumber byte, size int64, err error) {
	first, err := reader.ReadByte()
	if err != nil {
		return 0, 0, err
	}
	typeNumber = first >> sizeBitsInFirstByte & 0b111
	size = int64(first & 0b1111)
	if hasMore := first&0x80 != 0; hasMore {
		high, err := binary.ReadUvarint(reader)
		if err != nil {
			return 0, 0, err
		}
		if high > math.MaxInt64>>sizeBitsInFirstByte {
			return 0, 0, errors.New("the size is too large")
		}
		size |= int64(high) << sizeBitsInFirstByte
	}
	return typeNumber, size, nil
}

// readBaseDistance reads how far before a delta its base starts, which is at most limit.
func readBaseDistance(reader *bytes.Reader, limit int) (int, error) {
	// An int can have 32 bits, which the next shift could overflow before the check.
	distance := int64(0)
	for {
		next, err := reader.ReadByte()
		if err != nil {
			return 0, err
		}
		distance = distance<<7 | int64(next&0x7f)
		if distance > int64(limit) {
			return 0, errors.New("the base of the delta starts before the packfile")
		}
		if hasMore := next&0x80 != 0; !hasMore {
			return int(distance), nil
		}
		// Adding 1 for each following byte gives every distance only one encoding.
		distance++
	}
}

// inflate reads compressed data that must have the given size after decompression. It leaves the reader at the
// first byte after the compressed data.
func inflate(reader *bytes.Reader, size int64) ([]byte, error) {
	decompressor, err := zlib.NewReader(reader)
	if err != nil {
		return nil, err
	}
	var data bytes.Buffer
	if _, err := io.CopyN(&data, decompressor, size); errors.Is(err, io.EOF) {
		return nil, errors.New("the data is smaller than its size")
	} else if err != nil {
		return nil, err
	}
	// Reading to the end also checks the checksum of the compressed data.
	extra, err := io.CopyN(io.Discard, decompressor, 1)
	if extra > 0 {
		return nil, errors.New("the data is larger than its size")
	}
	if !errors.Is(err, io.EOF) {
		return nil, err
	}
	return data.Bytes(), nil
}

// unexpectedEOF returns err as an io.ErrUnexpectedEOF if the input ended where more must follow.
func unexpectedEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
