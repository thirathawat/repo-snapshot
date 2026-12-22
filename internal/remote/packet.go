package remote

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const packetLengthSize = 4

type packetKind int

const (
	dataPacket packetKind = iota
	// delimiterPacket separates the sections of a message.
	delimiterPacket
	// flushPacket ends a message.
	flushPacket
)

type packet struct {
	kind packetKind
	data []byte
}

// text returns the data of a packet that holds a line of text, without the optional line break.
func (p packet) text() string {
	return strings.TrimSuffix(string(p.data), "\n")
}

// readPacket reads the next packet. It returns an error if the packet has an error message from the server.
func readPacket(reader io.Reader) (packet, error) {
	encodedLength := make([]byte, packetLengthSize)
	if _, err := io.ReadFull(reader, encodedLength); err != nil {
		return packet{}, unexpectedEOF(err)
	}
	length, err := strconv.ParseUint(string(encodedLength), 16, 16)
	if err != nil {
		return packet{}, fmt.Errorf("invalid packet length %q", encodedLength)
	}
	switch {
	case length == 0:
		return packet{kind: flushPacket}, nil
	case length == 1:
		return packet{kind: delimiterPacket}, nil
	case length < packetLengthSize:
		return packet{}, fmt.Errorf("invalid packet length %d", length)
	}

	data := make([]byte, length-packetLengthSize)
	if _, err := io.ReadFull(reader, data); err != nil {
		return packet{}, unexpectedEOF(err)
	}
	result := packet{data: data}
	if message, isError := strings.CutPrefix(result.text(), "ERR "); isError {
		return packet{}, serverError(message)
	}
	return result, nil
}

// unexpectedEOF returns err as an io.ErrUnexpectedEOF if the input ended where a packet must follow.
func unexpectedEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

func serverError(message string) error {
	// Quoting keeps control characters from the server out of the terminal.
	return fmt.Errorf("the server reported %q", strings.TrimSpace(message))
}

// encodePacket returns a packet with a line of text.
func encodePacket(text string) string {
	return fmt.Sprintf("%04x%s\n", packetLengthSize+len(text)+1, text)
}

// encodeCommand returns the request for a command of protocol version 2.
func encodeCommand(name string, args ...string) string {
	var request strings.Builder
	request.WriteString(encodePacket("command=" + name))
	request.WriteString("0001")
	for _, arg := range args {
		request.WriteString(encodePacket(arg))
	}
	request.WriteString("0000")
	return request.String()
}
