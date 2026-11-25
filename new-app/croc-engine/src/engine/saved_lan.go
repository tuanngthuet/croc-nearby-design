package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/schollz/croc/v11/src/discovery"
	"github.com/schollz/croc/v11/src/savedpeer"
)

const savedMulticastPort = 43129

type savedLANPeer struct {
	address *net.UDPAddr
	seen    time.Time
}
type savedLAN struct {
	udp   *net.UDPConn
	peers map[string]savedLANPeer
	err   string
}
type savedPresence struct {
	Version int    `json:"v"`
	Kind    string `json:"kind"`
	UUID    string `json:"uuid"`
	Port    int    `json:"port"`
}

// Android injects public-API interface snapshots; multicast protocol stays here.
func (e *Engine) SavedDiscoveryInterfaces(provider discovery.InterfaceProvider) {
	e.saved.mu.Lock()
	e.saved.interfaces = provider
	e.saved.mu.Unlock()
}
func (e *Engine) runSavedLAN(ctx context.Context) {
	u, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return
	}
	defer u.Close()
	stop := context.AfterFunc(ctx, func() { u.Close() })
	defer stop()
	e.saved.mu.Lock()
	provider := e.saved.interfaces
	e.saved.lan = &savedLAN{udp: u, peers: map[string]savedLANPeer{}}
	e.saved.mu.Unlock()
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() {
		buf := make([]byte, 513)
		for {
			n, source, err := u.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if n > 512 {
				continue
			}
			var msg map[string]string
			if json.Unmarshal(buf[:n], &msg) != nil {
				continue
			}
			e.saved.mu.Lock()
			peer, ok := e.saved.lan.peers[msg["uuid"]]
			e.saved.mu.Unlock()
			if !ok || !peer.address.IP.Equal(source.IP) || peer.address.Port != source.Port || time.Since(peer.seen) > discovery.PeerExpiryTimeout {
				continue
			}
			_ = e.receiveSavedStep(msg, "lan")
		}
	})
	payload := func() []byte {
		raw, _ := json.Marshal(savedPresence{1, "croc-chat", e.savedStore().Identity().ID, u.LocalAddr().(*net.UDPAddr).Port})
		return raw
	}
	report := func(err error) {
		e.saved.mu.Lock()
		if e.saved.lan != nil {
			if err != nil {
				e.saved.lan.err = err.Error()
			} else {
				e.saved.lan.err = ""
			}
		}
		e.saved.mu.Unlock()
	}
	err = discovery.RunMulticast(ctx, savedMulticastPort, provider, payload, func(ip net.IP, raw []byte, _ string) { e.observeSavedLAN(ip, raw) }, report)
	if ctx.Err() == nil {
		report(err)
		<-ctx.Done()
	}
}
func (e *Engine) observeSavedLAN(ip net.IP, raw []byte) {
	if ip.To4() == nil || (!ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()) || len(raw) > 512 {
		return
	}
	var ann savedPresence
	if json.Unmarshal(raw, &ann) != nil || ann.Version != 1 || ann.Kind != "croc-chat" || len(ann.UUID) != 36 || ann.Port < 1 || ann.Port > 65535 {
		return
	}
	s := e.savedStore()
	local := s.Identity()
	if ann.UUID == local.ID {
		return
	}
	cred, err := s.ControlPeer(ann.UUID)
	if err != nil {
		return
	}
	e.saved.mu.Lock()
	if e.saved.lan == nil {
		e.saved.mu.Unlock()
		return
	}
	e.saved.lan.peers[ann.UUID] = savedLANPeer{&net.UDPAddr{IP: append(net.IP(nil), ip...), Port: ann.Port}, time.Now()}
	h := e.saved.handshakes[cred.PairID]
	wanted := h != nil && h.signaledBy == ""
	e.saved.mu.Unlock()
	if wanted {
		e.ensureSavedHandshake(cred)
	}
	e.wakeSaved()
}
func (e *Engine) savedLANAvailableLocked(id string) bool {
	if e.saved.lan == nil {
		return false
	}
	p, ok := e.saved.lan.peers[id]
	return ok && time.Since(p.seen) <= discovery.PeerExpiryTimeout
}
func (e *Engine) sendSavedLANStep(cred savedpeer.ControlCredential, data map[string]string) error {
	e.saved.mu.Lock()
	if !e.savedLANAvailableLocked(cred.PeerID) {
		e.saved.mu.Unlock()
		return errors.New("LAN peer unavailable")
	}
	u := e.saved.lan.udp
	address := e.saved.lan.peers[cred.PeerID].address
	e.saved.mu.Unlock()
	raw, _ := json.Marshal(data)
	_, err := u.WriteToUDP(raw, address)
	return err
}
