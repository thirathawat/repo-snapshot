package remote

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadPacket(t *testing.T) {
	reader := strings.NewReader("0009text\n0008text000400010000")
	for i, want := range []packet{
		{kind: dataPacket, data: []byte("text\n")},
		{kind: dataPacket, data: []byte("text")},
		{kind: dataPacket},
		{kind: delimiterPacket},
		{kind: flushPacket},
	} {
		got, err := readPacket(reader)
		if err != nil || got.kind != want.kind || string(got.data) != string(want.data) {
			t.Errorf("packet %d = %v, %v, want %v", i, got, err, want)
		}
	}
	if got, err := readPacket(reader); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("readPacket() at the end = %v, %v, want %v", got, err, io.ErrUnexpectedEOF)
	}
}

func TestReadPacketRejectsInvalidPacket(t *testing.T) {
	for _, input := range []string{"", "00", "0003", "xxxx", "-001", "0009tex", "<!DOCTYPE html>"} {
		if got, err := readPacket(strings.NewReader(input)); err == nil {
			t.Errorf("readPacket() of %q = %v, want an error", input, got)
		}
	}
}

func TestReadPacketReturnsServerError(t *testing.T) {
	_, err := readPacket(strings.NewReader("0010ERR not ours"))
	if err == nil || !strings.Contains(err.Error(), "not ours") {
		t.Errorf("readPacket() error = %v, want the message from the server", err)
	}
}
