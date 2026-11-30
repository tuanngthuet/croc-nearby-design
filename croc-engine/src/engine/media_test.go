package engine

import (
	"bytes"
	"testing"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/src/codephrase"
	"github.com/schollz/croc/v11/src/croc"
)

func TestMediaQUICConsentFramesAndStop(t *testing.T) {
	for _, accept := range []bool{false, true} {
		t.Run(map[bool]string{false: "reject", true: "stream"}[accept], func(t *testing.T) {
			sender, receiver := New(), New()
			defer sender.Shutdown()
			defer receiver.Shutdown()
			sender.EnableMedia(true)
			receiver.EnableMedia(true)
			addr, err := receiver.ListenNearby(NearbyListenerConfig{PairingRequired: true, CrocDirect: true, Address: "127.0.0.1:0", Name: "Viewer", Token: "media-token", Destination: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			_, err = sender.ListenNearby(NearbyListenerConfig{PairingRequired: true, CrocDirect: true, Address: "127.0.0.1:0", Name: "Screen", Token: "screen-token", Destination: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			if _, failure := sender.ConnectNearby(NearbyConnectRequest{Address: addr, PeerToken: "media-token"}); failure != nil {
				t.Fatal(failure)
			}
			display := waitEvent(t, sender, EventConsentRequested).Payload.(ConsentRequest)
			input := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if display.Kind != "pairing_display" || input.Kind != "pairing_input" {
				t.Fatal("missing native PAKE prompts")
			}
			code := display.CodePhrase
			if !accept {
				for code == display.CodePhrase {
					code, err = codephrase.Generate()
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if sender.ReplyConsent(display.ID, true) {
				t.Fatal("code display unexpectedly requires confirmation")
			}
			if !receiver.ReplyPairingCode(input.ID, code) {
				t.Fatal("pairing reply rejected")
			}

			if !accept {
				waitEvent(t, sender, enginesession.EventTransferFailed)
				waitEvent(t, receiver, enginesession.EventTransferFailed)
				if sender.NearbyConnection() != nil || receiver.NearbyConnection() != nil {
					t.Fatal("wrong code created an authenticated connection")
				}
				return
			}
			waitEvent(t, sender, "connection.connected")
			waitEvent(t, receiver, "connection.connected")
			if _, failure := sender.StartMedia(NearbySendRequest{PeerToken: "media-token", LocalName: "Screen"}); failure != nil {
				t.Fatal(failure)
			}
			waitMediaWithoutConsent(t, sender)
			waitMediaWithoutConsent(t, receiver)
			if _, err := sender.SendByCode(SendRequest{Text: "busy"}); err == nil || err.Code != enginesession.ErrTransferInProgress {
				t.Fatal("file allowed during media")
			}
			payload := bytes.Repeat([]byte{0, 0, 0, 1, 0x65}, 600)
			if !sender.PushMedia(payload, 1234, 1) {
				t.Fatal("push failed")
			}
			deadline := time.Now().Add(3 * time.Second)
			var got *MediaFrame
			for got == nil && time.Now().Before(deadline) {
				got = receiver.PollMedia()
				time.Sleep(time.Millisecond)
			}
			if got == nil || !bytes.Equal(got.Data, payload) || got.Timestamp != 1234 {
				t.Fatal("media payload mismatch")
			}
			if receiver.MediaStatus().Route != "quic_udp_lan" {
				t.Fatal("incorrect route")
			}
			inputEvents := []croc.RemoteInput{{Type: "mouseMove", X: .3, Y: .7}, {Type: "key", Code: "ArrowDown", Down: true}}
			if receiver.SendRemoteInput(inputEvents) == nil {
				t.Fatal("remote input bypassed host permission")
			}
			if err := sender.AllowRemoteControl(true); err != nil {
				t.Fatal(err)
			}
			deadline = time.Now().Add(time.Second)
			for !receiver.MediaStatus().ControlAllowed && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if err := receiver.SendRemoteInput(inputEvents); err != nil {
				t.Fatal(err)
			}
			var events []croc.RemoteInput
			deadline = time.Now().Add(time.Second)
			for len(events) == 0 && time.Now().Before(deadline) {
				events = sender.PollRemoteInput()
				time.Sleep(time.Millisecond)
			}
			if len(events) != 2 || events[0].X != .3 || events[1].Code != "ArrowDown" {
				t.Fatalf("input did not share media connection: %+v", events)
			}
			if err := sender.AllowRemoteControl(false); err != nil {
				t.Fatal(err)
			}
			deadline = time.Now().Add(time.Second)
			for receiver.MediaStatus().ControlAllowed && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if receiver.SendRemoteInput(inputEvents) == nil {
				t.Fatal("permission revocation did not stop input")
			}
			if err := sender.SetMediaVideoFormat(croc.MediaVideoFormat{Codec: "h264", Width: 1080, Height: 2400}); err != nil {
				t.Fatal(err)
			}
			deadline = time.Now().Add(time.Second)
			for receiver.MediaStatus().VideoHeight != 2400 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if receiver.MediaStatus().VideoWidth != 1080 || receiver.MediaStatus().VideoHeight != 2400 {
				t.Fatal("portrait video format lost")
			}

			until := time.Now().Add(12 * time.Second)
			for time.Now().Before(until) {
				sender.PushMedia(payload, 1235, 1)
				receiver.PollMedia()
				time.Sleep(40 * time.Millisecond)
				if sender.MediaStatus().State != "streaming" || receiver.MediaStatus().State != "streaming" {
					t.Fatalf("feedback lifetime: sender=%+v receiver=%+v events=%+v / %+v", sender.MediaStatus(), receiver.MediaStatus(), sender.PollEvents(64), receiver.PollEvents(64))
				}
			}
			// A missing encoded frame must request recovery immediately, even
			// when no following delta frame is allowed into the decoder queue.
			time.Sleep(50 * time.Millisecond)
			for receiver.PollMedia() != nil {
			}
			previous := receiver.MediaStatus().ReceivedFrames
			sender.mediaRuntime(true).sequence.Add(1)
			if !sender.PushMedia(payload, 7777, 0) {
				t.Fatal("delta push failed")
			}
			deadline = time.Now().Add(2 * time.Second)
			for receiver.MediaStatus().ReceivedFrames == previous && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !receiver.MediaStatus().Keyframe || receiver.MediaStatus().SequenceGaps == 0 {
				t.Fatalf("missing recovery feedback: %+v", receiver.MediaStatus())
			}
			deadline = time.Now().Add(2 * time.Second)
			for !sender.MediaStatus().Keyframe && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !sender.MediaStatus().Keyframe {
				t.Fatal("keyframe request did not reach sender")
			}
			if !sender.PushMedia(payload, 7778, 1) {
				t.Fatal("recovery push failed")
			}
			deadline = time.Now().Add(2 * time.Second)
			var recovery *MediaFrame
			for recovery == nil && time.Now().Before(deadline) {
				recovery = receiver.PollMedia()
				time.Sleep(time.Millisecond)
			}
			if recovery == nil || recovery.Timestamp != 7778 || receiver.MediaStatus().Keyframe {
				t.Fatalf("keyframe did not recover decoder stream: %+v / %+v", recovery, receiver.MediaStatus())
			}

			if sender.NearbyConnection() == nil || receiver.NearbyConnection() == nil {
				t.Fatal("stream replaced the device connection")
			}
			sessionID := sender.NearbyConnection().ID
			receiverSessionID := receiver.NearbyConnection().ID
			sender.StopMedia()
			waitEvent(t, sender, enginesession.EventTransferCancelled)
			waitEvent(t, receiver, enginesession.EventTransferCancelled)
			deadline = time.Now().Add(time.Second)
			for (sender.TransferActive() || receiver.TransferActive()) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if sender.TransferActive() || receiver.TransferActive() {
				t.Fatal("media did not release engine")
			}
			if sender.NearbyConnection() == nil || receiver.NearbyConnection() == nil {
				t.Fatal("stopping stream disconnected CrocDrop")
			}
			if sender.NearbyConnection().ID != sessionID || receiver.NearbyConnection().ID != receiverSessionID {
				t.Fatal("stopping stream replaced the accepted session")
			}
			if _, failure := receiver.StartMedia(NearbySendRequest{PeerToken: "screen-token", LocalName: "Viewer"}); failure != nil {
				t.Fatal(failure)
			}
			waitMediaWithoutConsent(t, sender)
			waitMediaWithoutConsent(t, receiver)
			sender.DisconnectNearbyConnection()
			deadline = time.Now().Add(3 * time.Second)
			for (sender.MediaStatus().State != "off" || receiver.MediaStatus().State != "off" || receiver.NearbyConnection() != nil) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if sender.MediaStatus().State != "off" || receiver.MediaStatus().State != "off" {
				t.Fatal("media survived disconnect")
			}
			if _, failure := receiver.StartMedia(NearbySendRequest{PeerToken: "screen-token"}); failure == nil {
				t.Fatal("reused disconnected screen permission")
			}

		})
	}
}

func waitMediaWithoutConsent(t *testing.T, e *Engine) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, event := range e.PollEvents(64) {
			switch event.Type {
			case EventConsentRequested:
				t.Fatal("connected screen sharing requested another consent")
			case "media.started":
				return
			case enginesession.EventTransferFailed:
				t.Fatalf("media failed: %+v", event.Error)
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("connected media did not start")
}
func TestMediaRequiresAcceptedDeviceConnection(t *testing.T) {
	e := New()
	defer e.Shutdown()
	e.EnableMedia(true)
	if _, failure := e.StartMedia(NearbySendRequest{PeerToken: "not-connected", Address: "127.0.0.1:9000"}); failure == nil {
		t.Fatal("started screen without device connection")
	}
}
