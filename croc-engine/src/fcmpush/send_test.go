package fcmpush

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDirectFCMOAuthAndPlatformPayloads(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{ProjectID: "croc-test-project", ClientEmail: "test@croc-test-project.iam.gserviceaccount.com", PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}
	var grants, sends atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			grants.Add(1)
			r.ParseForm()
			parts := strings.Split(r.Form.Get("assertion"), ".")
			if len(parts) != 3 {
				t.Error("missing JWT")
				w.WriteHeader(400)
				return
			}
			digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
			if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig) != nil {
				t.Error("invalid JWT signature")
			}
			raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
			var claims map[string]any
			json.Unmarshal(raw, &claims)
			if claims["scope"] != "https://www.googleapis.com/auth/firebase.messaging" || claims["iss"] != cfg.ClientEmail || claims["aud"] != server.URL+"/token" {
				t.Error("incorrect OAuth claims")
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "private-access-token", "expires_in": 3600})
			return
		}
		if r.URL.Path != "/send" {
			t.Errorf("unexpected API: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer private-access-token" {
			t.Error("missing access token")
		}
		var body struct {
			Message map[string]json.RawMessage `json:"message"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid JSON")
		}
		var data map[string]string
		json.Unmarshal(body.Message["data"], &data)
		if len(data) != 2 || data["uuid"] != "11111111-1111-4111-8111-111111111111" || data["step"] != "HELLO" {
			t.Error("FCM must only carry UUID and handshake step")
		}
		if len(body.Message["android"]) == 0 && len(body.Message["webpush"]) == 0 {
			t.Error("missing target platform configuration")
		}
		sends.Add(1)
		json.NewEncoder(w).Encode(map[string]string{"name": "projects/croc-test-project/messages/test"})
	}))
	defer server.Close()
	sender, err := NewSender(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sender.tokenURL = server.URL + "/token"
	sender.sendURL = server.URL + "/send"
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, platform := range []string{"android", "desktop", "desktop"} {
		wg.Go(func() {
			if err := sender.Send(ctx, "receiver-token", platform, map[string]string{"uuid": "11111111-1111-4111-8111-111111111111", "step": "HELLO"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if grants.Load() != 1 || sends.Load() != 3 {
		t.Fatal("OAuth token was not cached or a platform did not send", grants.Load(), sends.Load())
	}
	public, _ := json.Marshal(cfg.Public())
	if strings.Contains(string(public), "PRIVATE KEY") || strings.Contains(string(public), cfg.ClientEmail) {
		t.Fatal("public config exposed credentials")
	}
}
