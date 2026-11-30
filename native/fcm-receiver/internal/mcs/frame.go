// Package mcs implements the MCS framing, login, heartbeat and reconnect loop.
package mcs

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"google.golang.org/protobuf/proto"
)

const MCSVersion = 41 // raw byte; legacy 38 also accepted on read

// maxStanzaSize bounds a single inbound payload. The length prefix is attacker
// controlled, so without a cap a hostile or corrupt peer could announce a huge
// length and force an unbounded allocation. FCM data payloads run to a few KB;
// 1 MiB is far above any legitimate stanza.
const maxStanzaSize = 1 << 20

// MCS stanza tags (ordinal).
const (
	TagHeartbeatPing     = byte(0)
	TagHeartbeatAck      = byte(1)
	TagLoginRequest      = byte(2)
	TagLoginResponse     = byte(3)
	TagClose             = byte(4)
	TagIqStanza          = byte(7)
	TagDataMessageStanza = byte(8)
	TagStreamErrorStanza = byte(10)
)

type Writer struct {
	w           io.Writer
	versionSent bool
}

func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

// Reset re-arms the version byte for a fresh connection.
func (w *Writer) Reset(conn io.Writer) { w.w = conn; w.versionSent = false }

func (w *Writer) WriteStanza(tag byte, msg proto.Message) error {
	b, err := proto.MarshalOptions{AllowPartial: true}.Marshal(msg)
	if err != nil {
		return err
	}
	var hdr []byte
	if !w.versionSent {
		hdr = append(hdr, MCSVersion)
		w.versionSent = true
	}
	hdr = append(hdr, tag)
	var lv [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(lv[:], uint64(len(b)))
	hdr = append(hdr, lv[:n]...)
	if _, err := w.w.Write(hdr); err != nil {
		return err
	}
	_, err = w.w.Write(b)
	return err
}

type Reader struct {
	r          *bufio.Reader
	versionGot bool
}

func NewReader(r *bufio.Reader) *Reader { return &Reader{r: r} }

func (r *Reader) ReadVersion() (byte, error) {
	v, err := r.r.ReadByte()
	if err != nil {
		return 0, err
	}
	if v < MCSVersion && v != 38 {
		return v, errors.New("mcs: bad protocol version")
	}
	r.versionGot = true
	return v, nil
}

// ReadStanza returns the tag and the raw protobuf payload. Caller unmarshals by tag.
func (r *Reader) ReadStanza() (byte, []byte, error) {
	tag, err := r.r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	n, err := binary.ReadUvarint(r.r) // incremental; bufio.Reader is an io.ByteReader
	if err != nil {
		return 0, nil, err
	}
	if n > maxStanzaSize {
		return 0, nil, fmt.Errorf("mcs: stanza length %d exceeds limit %d", n, maxStanzaSize)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r.r, payload); err != nil {
		return 0, nil, err
	}
	return tag, payload, nil
}
