// Package fcmpush sends FCM HTTP v1 messages and receives desktop pushes.
package fcmpush

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Config struct {
	ProjectID    string `json:"project_id"`
	SenderID     string `json:"sender_id"`
	APIKey       string `json:"api_key"`
	AndroidAppID string `json:"android_app_id"`
	DesktopAppID string `json:"desktop_app_id"`
	VAPIDKey     string `json:"vapid_key"`
	ClientEmail  string `json:"client_email"`
	PrivateKey   string `json:"private_key"`
	PushEndpoint string `json:"push_endpoint,omitempty"`
	PushSecret   string `json:"push_secret,omitempty"`
}

func (c Config) Public() map[string]string {
	return map[string]string{"project_id": c.ProjectID, "sender_id": c.SenderID, "api_key": c.APIKey, "android_app_id": c.AndroidAppID, "desktop_app_id": c.DesktopAppID, "vapid_key": c.VAPIDKey}
}

var projectPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{4,62}$`)

type Sender struct {
	cfg      Config
	key      *rsa.PrivateKey
	http     *http.Client
	mu       sync.Mutex
	token    string
	expires  time.Time
	tokenURL string
	sendURL  string
	pushURL  string
}

func NewSender(c Config) (*Sender, error) {
	httpClient := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if endpoint := strings.TrimSpace(c.PushEndpoint); endpoint != "" {
		parsed, err := url.Parse(endpoint)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			return nil, errors.New("FCM_PUSH_ENDPOINT trong .env không hợp lệ")
		}
		return &Sender{cfg: c, http: httpClient, pushURL: endpoint}, nil
	}
	if !projectPattern.MatchString(c.ProjectID) || c.ClientEmail == "" {
		return nil, errors.New("Điền FIREBASE_PROJECT_ID và FIREBASE_CLIENT_EMAIL trong .env rồi build lại")
	}
	block, _ := pem.Decode([]byte(c.PrivateKey))
	if block == nil {
		return nil, errors.New("FIREBASE_PRIVATE_KEY trong .env không hợp lệ")
	}
	var key *rsa.PrivateKey
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err == nil {
		key, _ = parsed.(*rsa.PrivateKey)
	} else {
		key, _ = x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	if key == nil || key.N.BitLen() < 2048 {
		return nil, errors.New("FCM cần RSA private key hợp lệ, tối thiểu 2048 bit")
	}
	return &Sender{cfg: c, key: key, http: httpClient, tokenURL: "https://oauth2.googleapis.com/token", sendURL: "https://fcm.googleapis.com/v1/projects/" + c.ProjectID + "/messages:send"}, nil
}
func (s *Sender) accessToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && time.Until(s.expires) > time.Minute {
		return s.token, nil
	}
	now := time.Now()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iss": s.cfg.ClientEmail, "scope": "https://www.googleapis.com/auth/firebase.messaging", "aud": s.tokenURL, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	unsigned := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", errors.New("FCM token signing failed")
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)}}
	req, err := http.NewRequestWithContext(ctx, "POST", s.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.http.Do(req)
	if err != nil {
		return "", errors.New("Không kết nối được API cấp token FCM")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", errors.New("Google từ chối credential gửi FCM; kiểm tra .env và quyền Firebase Cloud Messaging API")
	}
	var out struct {
		Token   string `json:"access_token"`
		Expires int64  `json:"expires_in"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 32<<10)).Decode(&out) != nil || out.Token == "" || out.Expires <= 0 {
		return "", errors.New("Invalid FCM access token response")
	}
	s.token = out.Token
	s.expires = now.Add(time.Duration(out.Expires) * time.Second)
	return s.token, nil
}
func (s *Sender) Send(ctx context.Context, token, platform string, data map[string]string) error {
	if len(data) != 2 || len(data["uuid"]) != 36 || (data["step"] != "HELLO" && data["step"] != "READY" && data["step"] != "ACK") {
		return errors.New("FCM only accepts UUID and rendezvous handshake step")
	}
	if token == "" || len(token) > 2048 {
		return errors.New("Thiết bị chưa có token nhận FCM; hãy ghép đôi lại khi FCM sẵn sàng")
	}
	size := 0
	for k, v := range data {
		size += len(k) + len(v)
	}
	if size > 3500 {
		return errors.New("FCM control message too large")
	}
	if s.pushURL != "" {
		if platform == "" {
			platform = "desktop"
		}
		body, _ := json.Marshal(map[string]any{"token": token, "platform": platform, "data": data})
		req, err := http.NewRequestWithContext(ctx, "POST", s.pushURL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		if s.cfg.PushSecret != "" {
			req.Header.Set("Authorization", "Bearer "+s.cfg.PushSecret)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := s.http.Do(req)
		if err != nil {
			return errors.New("Không gửi được yêu cầu qua push backend")
		}
		defer res.Body.Close()
		io.Copy(io.Discard, io.LimitReader(res.Body, 32<<10))
		if res.StatusCode/100 != 2 {
			return errors.New("Push backend từ chối tin nhắn FCM")
		}
		return nil
	}
	access, err := s.accessToken(ctx)
	if err != nil {
		return err
	}
	message := map[string]any{"token": token, "data": data}
	if platform == "android" {
		message["android"] = map[string]any{"priority": "high", "ttl": "30s"}
	} else {
		message["webpush"] = map[string]any{"headers": map[string]string{"TTL": "30", "Urgency": "high"}}
	}
	body, _ := json.Marshal(map[string]any{"message": message})
	req, err := http.NewRequestWithContext(ctx, "POST", s.sendURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.http.Do(req)
	if err != nil {
		return errors.New("Không gửi được yêu cầu FCM")
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 32<<10))
	if res.StatusCode == 401 {
		s.mu.Lock()
		s.token = ""
		s.mu.Unlock()
	}
	if res.StatusCode/100 != 2 {
		return errors.New("FCM từ chối tin nhắn; kiểm tra token thiết bị, project và quyền gửi")
	}
	return nil
}
