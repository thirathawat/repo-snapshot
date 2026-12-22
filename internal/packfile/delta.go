package packfile

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/thirathawat/repo-snapshot/internal/object"
)

const (
	copyFlag          = 0x80
	copyOffsetBytes   = 4
	copyArgumentBytes = 7
	// defaultCopySize is the size of a copy that gives its size as 0.
	defaultCopySize = 0x10000
)

// delta builds an object from a base, which is another object in the pack.
type delta struct {
	// offset is where the entry with the delta starts.
	offset int
	data   []byte
}

// resolveDeltas returns the objects in entries with the ones that the deltas build.
func resolveDeltas(entries packEntries) (map[object.Hash]object.Object, error) {
	resolved := map[object.Hash]object.Object{}
	// Each object can be the base of deltas, including an object that a delta built.
	bases := entries.objects
	for len(bases) > 0 {
		base := bases[len(bases)-1]
		bases = bases[:len(bases)-1]
		hash := base.Hash()
		resolved[hash] = base.Object

		deltas := append(entries.deltasByOffset[base.offset], entries.deltasByHash[hash]...)
		delete(entries.deltasByOffset, base.offset)
		delete(entries.deltasByHash, hash)
		for _, delta := range deltas {
			data, err := applyDelta(base.Data, delta.data)
			if err != nil {
				return nil, fmt.Errorf("apply the delta at byte %d: %w", delta.offset, unexpectedEOF(err))
			}
			bases = append(bases, packedObject{delta.offset, object.Object{Type: base.Type, Data: data}})
		}
	}
	if len(entries.deltasByOffset) > 0 || len(entries.deltasByHash) > 0 {
		return nil, errors.New("the base of a delta is missing")
	}
	return resolved, nil
}

// applyDelta returns the data that delta builds from copies of parts of base and from data of its own.
func applyDelta(base, delta []byte) ([]byte, error) {
	reader := bytes.NewReader(delta)
	baseSize, err := binary.ReadUvarint(reader)
	if err != nil {
		return nil, err
	}
	if baseSize != uint64(len(base)) {
		return nil, fmt.Errorf("the base has %d bytes, want %d", len(base), baseSize)
	}
	resultSize, err := binary.ReadUvarint(reader)
	if err != nil {
		return nil, err
	}

	var result []byte
	for reader.Len() > 0 {
		instruction, err := reader.ReadByte()
		if err != nil {
			return nil, err
		}
		var part []byte
		if instruction&copyFlag != 0 {
			part, err = readCopy(reader, instruction, base)
		} else {
			part, err = readInsert(reader, instruction)
		}
		if err != nil {
			return nil, err
		}
		if uint64(len(result)+len(part)) > resultSize {
			return nil, fmt.Errorf("the result is larger than %d bytes", resultSize)
		}
		result = append(result, part...)
	}
	if uint64(len(result)) != resultSize {
		return nil, fmt.Errorf("the result has %d bytes, want %d", len(result), resultSize)
	}
	return result, nil
}

// readCopy returns the part of base that a copy instruction names.
func readCopy(reader *bytes.Reader, instruction byte, base []byte) ([]byte, error) {
	// Each of the low 7 bits tells whether a byte of the arguments follows. The other bytes are 0.
	var arguments [8]byte
	for i := range copyArgumentBytes {
		if instruction&(1<<i) == 0 {
			continue
		}
		value, err := reader.ReadByte()
		if err != nil {
			return nil, err
		}
		arguments[i] = value
	}
	offset := uint64(binary.LittleEndian.Uint32(arguments[:copyOffsetBytes]))
	size := uint64(binary.LittleEndian.Uint32(arguments[copyOffsetBytes:]))
	if size == 0 {
		size = defaultCopySize
	}
	if offset+size > uint64(len(base)) {
		return nil, errors.New("a copy goes past the end of the base")
	}
	return base[offset : offset+size], nil
}

// readInsert returns the next size bytes, which an insert instruction adds to the result.
func readInsert(reader *bytes.Reader, size byte) ([]byte, error) {
	if size == 0 {
		return nil, errors.New("invalid instruction 0")
	}
	data := make([]byte, size)
	_, err := io.ReadFull(reader, data)
	return data, err
}
