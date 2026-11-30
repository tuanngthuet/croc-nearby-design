package discovery

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCrocMulticastStartsStopsAndRestarts(t *testing.T) {
	s := NewService("Linux discovery test", 23456, CapFileSend)
	// Separate port from any running app/CLI. Actual multicast sockets are used.
	s.udpPort = 43719
	for i := 0; i < 2; i++ {
		if err := s.Start(); err != nil {
			t.Fatal(err)
		}
		s.SetDisplayName("Updated device name")
		s.SetControlPort(34567)
		var a Announcement
		if err := json.Unmarshal(s.announcement(), &a); err != nil {
			t.Fatal(err)
		}
		if a.DisplayName != "Updated device name" || a.ControlPort != 34567 {
			t.Fatal("stale announcement metadata")
		}
		done := make(chan struct{})
		go func() { s.Stop(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("Croc discovery did not stop")
		}
	}
}
