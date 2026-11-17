package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"sync"

	"github.com/croc-nearby/core/crocadapter"
	"github.com/croc-nearby/core/discovery"
	"github.com/croc-nearby/core/nearby"
	"github.com/croc-nearby/core/platformio"
	"github.com/croc-nearby/core/session"
)

//go:embed ui.html
var uiFS embed.FS

type server struct {
	mu    sync.Mutex
	mgr   *session.Manager
	disc  *discovery.Service
	devID *session.DeviceIdentity
}

func main() {
	id, err := session.NewDeviceIdentity()
	if err != nil {
		log.Fatalf("init identity: %v", err)
	}
	s := &server{
		mgr:   session.NewManager(),
		devID: id,
		disc: discovery.NewService(
			"Thiết bị của tôi",
			discovery.DefaultUDPPort+1,
			discovery.CapFileSend|discovery.CapFileReceive|discovery.CapCrocRelay,
		),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		data, _ := uiFS.ReadFile("ui.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/api/events", s.handleEvents)
	mux.HandleFunc("/api/send-code", s.handleSendByCode)
	mux.HandleFunc("/api/receive-code", s.handleReceiveByCode)
	mux.HandleFunc("/api/cancel", s.handleCancel)
	mux.HandleFunc("/api/qr", s.handleQR)
	mux.HandleFunc("/api/discovery/start", s.handleDiscoveryStart)
	mux.HandleFunc("/api/discovery/stop", s.handleDiscoveryStop)
	mux.HandleFunc("/api/discovery/peers", s.handleDiscoveryPeers)
	mux.HandleFunc("/api/nearby/send", s.handleSendToPeer)
	mux.HandleFunc("/api/capabilities", s.handleCapabilities)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	url := fmt.Sprintf("http://%s", ln.Addr().String())
	fmt.Printf("Croc Nearby đang chạy tại: %s\n", url)
	openAppWindow(url)

	log.Fatal(http.Serve(ln, mux))
}

func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
	evs := s.mgr.Bus().PollBatch(32)
	if evs == nil {
		evs = []session.EventEnvelope{}
	}
	writeJSON(w, evs)
}

func (s *server) handleSendByCode(w http.ResponseWriter, r *http.Request) {
	var req crocadapter.SendRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	h, sErr := s.mgr.StartTransfer()
	if sErr != nil {
		writeJSON(w, map[string]any{"error": sErr.Message})
		return
	}
	s.mgr.Run(h, func(h *session.TransferHandle) {
		crocadapter.ExecuteSend(h, req)
	})
	writeJSON(w, map[string]string{
		"transfer_id": h.TransferID,
		"attempt_id":  h.AttemptID,
	})
}

func (s *server) handleReceiveByCode(w http.ResponseWriter, r *http.Request) {
	var req crocadapter.ReceiveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	h, sErr := s.mgr.StartTransfer()
	if sErr != nil {
		writeJSON(w, map[string]any{"error": sErr.Message})
		return
	}
	s.mgr.Run(h, func(h *session.TransferHandle) {
		crocadapter.ExecuteReceive(h, req)
	})
	writeJSON(w, map[string]string{
		"transfer_id": h.TransferID,
		"attempt_id":  h.AttemptID,
	})
}

func (s *server) handleCancel(w http.ResponseWriter, r *http.Request) {
	s.mgr.Cancel("")
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *server) handleQR(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	qr, err := crocadapter.EncodeQR(crocadapter.WebReceiveURL(code))
	if err != nil {
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, qr)
}

func (s *server) handleDiscoveryStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DisplayName string `json:"display_name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.DisplayName != "" {
		s.disc.SetDisplayName(body.DisplayName)
	}
	if err := s.disc.Start(); err != nil {
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *server) handleDiscoveryStop(w http.ResponseWriter, r *http.Request) {
	s.disc.Stop()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *server) handleDiscoveryPeers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.disc.Peers())
}

func (s *server) handleSendToPeer(w http.ResponseWriter, r *http.Request) {
	var req nearby.PeerSendRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	h, sErr := s.mgr.StartTransfer()
	if sErr != nil {
		writeJSON(w, map[string]any{"error": sErr.Message})
		return
	}
	s.mgr.Run(h, func(h *session.TransferHandle) {
		nearby.ExecuteSendToPeer(h, s.devID, req)
	})
	writeJSON(w, map[string]string{
		"transfer_id": h.TransferID,
		"attempt_id":  h.AttemptID,
	})
}

func (s *server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, platformio.RuntimeCapabilities(false))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func openAppWindow(url string) {
	if runtime.GOOS == "windows" {
		if err := exec.Command("cmd", "/c", "start", "msedge", "--app="+url).Start(); err == nil {
			return
		}
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}
}
