package nearby

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"github.com/schollz/croc/v11/src/croc"
	"time"
)

// Compatibility names for platform providers. Protocol, authentication,
// packetization and QUIC sockets live in the cloned Croc implementation.
const MediaProfile = croc.MediaProfile
const MaxMediaFrame = croc.MaxMediaFrame
const MediaFragment = croc.MediaFragment
const mediaHeader = 24
const MediaDeadline = croc.MediaDeadline

var ErrUDPUnavailable = croc.ErrUDPUnavailable

type MediaFrame = croc.MediaFrame
type MediaAssembler = croc.MediaAssembler
type MediaConnection = croc.MediaConnection

var PacketizeMedia = croc.PacketizeMedia
var MediaStopped = croc.MediaStopped

func (s *Session) openCrocMedia(ctx context.Context, send bool) (*croc.MediaConnection, error) {
	if !s.crocDirect {
		return nil, errors.New("update Croc on both devices for native screen transport")
	}
	if err := s.deadline(15 * time.Second); err != nil {
		return nil, err
	}
	var code string
	if send {
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return nil, err
		}
		code = base64.RawURLEncoding.EncodeToString(secret[:])
		if err := s.Send("croc_screen_invitation", "media", code); err != nil {
			return nil, err
		}
	} else {
		if err := s.Read("croc_screen_invitation", "media", &code); err != nil {
			return nil, err
		}
		secret, err := base64.RawURLEncoding.Strict().DecodeString(code)
		if err != nil || len(secret) != 32 {
			return nil, errors.New("invalid Croc screen invitation")
		}
	}
	options := croc.Options{IsSender: send, SharedSecret: code, Curve: "p256", MediaSession: true, LocalNetwork: true, DisableLocal: true, DisableClipboard: true, HideSendInstructions: true, NoUpdateCheck: true}
	if send {
		options.Transport = croc.TransportQUIC
	}
	client, err := croc.NewCtx(ctx, options)
	if err != nil {
		return nil, err
	}
	return client.OpenMedia(s.conn)
}
func (s *Session) OpenMediaSender(ctx context.Context, _ Identity) (*MediaConnection, error) {
	return s.openCrocMedia(ctx, true)
}
func (s *Session) OpenMediaReceiver(ctx context.Context, _ Identity) (*MediaConnection, error) {
	return s.openCrocMedia(ctx, false)
}
