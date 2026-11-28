package discovery

import (
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

func testLoopback(t *testing.T) NetworkInterface {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			return NetworkInterface{Index: iface.Index, Name: iface.Name, Address: "127.0.0.1"}
		}
	}
	t.Fatal("loopback interface not found")
	return NetworkInterface{}
}
func unusedPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}
func TestMembershipChangesUseSuppliedInterfaceWithoutEnumeration(t *testing.T) {
	iface := testLoopback(t)
	var networks []NetworkInterface
	transport, err := openMulticast(unusedPort(t), func() ([]NetworkInterface, error) { return networks, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer transport.close()
	if err := transport.refresh(); err != nil {
		t.Fatal(err)
	}
	if len(transport.joined) != 0 {
		t.Fatal("joined a network despite an empty platform snapshot")
	}
	networks = []NetworkInterface{iface}
	if err := transport.refresh(); err != nil {
		t.Fatal(err)
	}
	if len(transport.joined) != 1 {
		t.Fatal("did not join supplied interface")
	}
	// Identical snapshots must not issue a duplicate JoinGroup.
	if err := transport.refresh(); err != nil {
		t.Fatal(err)
	}
	networks = nil
	if err := transport.refresh(); err != nil {
		t.Fatal(err)
	}
	if len(transport.joined) != 0 {
		t.Fatal("lost interface retained membership")
	}
	networks = []NetworkInterface{iface}
	if err := transport.refresh(); err != nil {
		t.Fatal(err)
	}
}
func TestMembershipErrorsAreReported(t *testing.T) {
	for _, test := range []struct {
		name     string
		provider InterfaceProvider
	}{
		{"provider failure", func() ([]NetworkInterface, error) { return nil, errors.New("platform unavailable") }},
		{"invalid address", func() ([]NetworkInterface, error) { return []NetworkInterface{{Index: 1, Address: "bad"}}, nil }},
		{"join failure", func() ([]NetworkInterface, error) {
			return []NetworkInterface{{Index: 1 << 29, Name: "missing", Address: "127.0.0.1"}}, nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := NewService("local", 12345, CapFileReceive)
			s.udpPort = unusedPort(t)
			s.SetInterfaceProvider(test.provider)
			if err := s.Start(); err == nil {
				s.Stop()
				t.Fatal("invalid platform snapshot silently accepted")
			}
		})
	}
}
func TestEmptyNetworkAllowsBLEAndReportsLaterProviderFailures(t *testing.T) {
	s := NewService("local", 12345, CapFileReceive)
	s.udpPort = unusedPort(t)
	var mu sync.Mutex
	fail := false
	s.SetInterfaceProvider(func() ([]NetworkInterface, error) {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return nil, errors.New("network lost")
		}
		return nil, nil
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	s.UpsertBLECandidate("other", "phone", "BLE", CapBLEBootstrap)
	if len(s.Peers()) != 1 {
		t.Fatal("BLE discovery requires a Wi-Fi connection")
	}
	mu.Lock()
	fail = true
	mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for s.NetworkError() == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s.NetworkError() == "" {
		t.Fatal("runtime interface failure was swallowed")
	}
}
