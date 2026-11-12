package message

import (
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/schollz/croc/v11/src/bundle"
	"github.com/schollz/croc/v11/src/comm"
	"github.com/schollz/croc/v11/src/compress"
	"github.com/schollz/croc/v11/src/crypt"
	log "github.com/schollz/croc/v11/src/logger"
)

func isBundle(kind Type) bool {
	switch kind {
	case TypeBundleRequest, TypeBundleOffer, TypeBundleReady, TypeBundleDone, TypeBundleClosed:
		return true
	}
	return false
}

const maxDecompressedMessageSize = 64 * 1024 * 1024

// ErrMessageTooLarge indicates that a message would exceed the maximum JSON
// size accepted by Decode after decompression.
var ErrMessageTooLarge = errors.New("message too large after decompression")

// Type is a message type
type Type string

const (
	TypeBundleRequest    Type = "bundle-request"
	TypeBundleOffer      Type = "bundle-offer"
	TypeBundleReady      Type = "bundle-ready"
	TypeBundleDone       Type = "bundle-done"
	TypeBundleClosed     Type = "bundle-closed"
	TypePAKE             Type = "pake"
	TypePAKEConfirm      Type = "pake-confirm"
	TypeTailcatOffer     Type = "tailcat-offer"
	TypeTailcatStatus    Type = "tailcat-status"
	TypeTransportSelect  Type = "transport-select"
	TypeExternalIP       Type = "externalip"
	TypeFinished         Type = "finished"
	TypeError            Type = "error"
	TypeCloseRecipient   Type = "close-recipient"
	TypeCloseSender      Type = "close-sender"
	TypeRecipientReady   Type = "recipientready"
	TypeFileInfo         Type = "fileinfo"
	TypeFileInfoStart    Type = "fileinfo-start"
	TypeFileInfoBatch    Type = "fileinfo-batch"
	TypeFileInfoEnd      Type = "fileinfo-end"
	TypeFilePrepared     Type = "file-prepared"
	TypeExactHashRequest Type = "exact-hash-request"
	TypeExactHashResult  Type = "exact-hash-result"
	TypeRelayStandby     Type = "relay-standby"
	TypeRelayRamp        Type = "relay-ramp"
	TypeSSHAuthorize     Type = "ssh-authorize"
	TypeSSHOffer         Type = "ssh-offer"
	TypeMediaOffer       Type = "media-offer"
	TypeMediaAccept      Type = "media-accept"
	TypeMediaTransport   Type = "media-transport"
)

// FeatureSSHRendezvous marks the unencrypted PAKE negotiation for a shared
// SSH terminal. Relays may use this fixed marker for aggregate telemetry; it
// contains no invitation, room, role, or terminal data.
const FeatureSSHRendezvous = "ssh-rendezvous-v1"

// Message is the possible payload for messaging
type Message struct {
	Type     Type     `json:"t,omitempty"`
	Version  int      `json:"v,omitempty"`
	Message  string   `json:"m,omitempty"`
	Bytes    []byte   `json:"b,omitempty"`
	Bytes2   []byte   `json:"b2,omitempty"`
	Num      int      `json:"n,omitempty"`
	Features []string `json:"f,omitempty"`
}

func (m Message) String() string {
	b, _ := json.Marshal(m)
	return string(b)
}

// Send will send out
func Send(c *comm.Comm, key []byte, m Message) (err error) {
	mSend, err := encodeWithCipher(key, m, maxDecompressedMessageSize, c.MessageCipher())
	if err != nil {
		return
	}
	err = c.Send(mSend)
	return
}

// Encode will convert to bytes
func Encode(key []byte, m Message) (b []byte, err error) {
	return encodeWithLimit(key, m, maxDecompressedMessageSize)
}

func encodeWithLimit(key []byte, m Message, maxJSONSize int) ([]byte, error) {
	return encodeWithCipher(key, m, maxJSONSize, nil)
}
func encodeWithCipher(key []byte, m Message, maxJSONSize int, a cipher.AEAD) (b []byte, err error) {
	b, err = json.Marshal(m)
	if err != nil {
		return
	}
	if len(b) > maxJSONSize {
		return nil, fmt.Errorf("%w: %d > %d", ErrMessageTooLarge, len(b), maxJSONSize)
	}
	if isBundle(m.Type) && len(b) > bundle.MaxControlBytes {
		return nil, fmt.Errorf("%w: bundle control exceeds 16 KiB", ErrMessageTooLarge)
	}
	b = compress.Compress(b)
	if key != nil {
		log.Debugf("writing %s message (encrypted)", m.Type)
		if a != nil {
			b, err = crypt.EncryptAEAD(b, a)
		} else {
			b, err = crypt.Encrypt(b, key)
		}
	} else {
		log.Debugf("writing %s message (unencrypted)", m.Type)
	}
	return
}

// Decode will convert from bytes
func Decode(key []byte, b []byte) (m Message, err error) {
	return DecodeWithLimit(key, b, maxDecompressedMessageSize)
}

// DecodeWithLimit decodes a message while bounding its decompressed JSON size.
func DecodeWithLimit(key []byte, b []byte, maxJSONSize int64) (Message, error) {
	return decodeWithCipher(key, b, maxJSONSize, nil)
}
func DecodeWithCipher(key, b []byte, a cipher.AEAD) (Message, error) {
	return decodeWithCipher(key, b, maxDecompressedMessageSize, a)
}
func decodeWithCipher(key []byte, b []byte, maxJSONSize int64, a cipher.AEAD) (m Message, err error) {
	if key != nil {
		if a != nil {
			b, err = crypt.DecryptAEAD(b, a)
		} else {
			b, err = crypt.Decrypt(b, key)
		}
		if err != nil {
			return
		}
	}
	b, err = compress.Decompress(b, maxJSONSize)
	if err != nil {
		err = fmt.Errorf("decompress message: %w", err)
		return
	}
	if len(b) > bundle.MaxControlBytes {
		// Inspect only the type before decoding base64 fields or inner JSON.
		var header struct {
			Type Type `json:"t"`
		}
		if err = json.Unmarshal(b, &header); err != nil {
			return
		}
		if isBundle(header.Type) {
			return m, fmt.Errorf("%w: bundle control exceeds 16 KiB", ErrMessageTooLarge)
		}
	}
	err = json.Unmarshal(b, &m)
	if err == nil {
		if key != nil {
			log.Debugf("read %s message (encrypted)", m.Type)
		} else {
			log.Debugf("read %s message (unencrypted)", m.Type)
		}
	}
	return
}
