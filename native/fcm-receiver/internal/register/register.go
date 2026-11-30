// Package register implements GCM register, Firebase Installations, and FCM
// web-push registration.
package register

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const gcmServerKey = "BDOU99-h67HcA6JeFXHbSNMu7e2yNNu3RzoMj8TM4W88jITfq7ZmPvIM1Iv-4_l2LxQcYwhqby2xGpWwzjfAnG4"

// Register3 returns the GCM token and the GCM subtype "wp:{bundle}#{uuid}".
// The subtype is later matched against each inbound message's subtype; it is not
// the Firebase appId and must not be passed to the installations call.
func Register3(ctx context.Context, h *http.Client, endpoint string, retries int, androidID, securityToken uint64, bundleID string) (token, gcmAppID string, err error) {
	gcmAppID = fmt.Sprintf("wp:%s#%s", bundleID, uuid.NewString())
	form := url.Values{
		"app":       {"org.chromium.linux"},
		"X-subtype": {gcmAppID},
		"device":    {strconv.FormatUint(androidID, 10)},
		"sender":    {gcmServerKey},
	}
	var lastErr error
	for attempt := 0; attempt < retries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Second)
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if e != nil {
			lastErr = e
			continue
		}
		req.Header.Set("Authorization", fmt.Sprintf("AidLogin %d:%d", androidID, securityToken))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, e := h.Do(req)
		if e != nil {
			lastErr = e
			continue
		}
		body, e := io.ReadAll(resp.Body)
		if e != nil {
			resp.Body.Close()
			lastErr = e
			continue
		}
		resp.Body.Close()
		s := strings.TrimSpace(string(body))
		if strings.Contains(s, "Error") { // a 200 can still carry Error=...; check before parsing
			lastErr = errors.New("register3: " + s)
			continue
		}
		if _, after, ok := strings.Cut(s, "="); ok {
			return after, gcmAppID, nil
		}
		lastErr = errors.New("register3: no token in body")
	}
	return "", "", lastErr
}

func newFID() (string, error) {
	b := make([]byte, 17)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[0] = 0x70 + (b[0] % 0x10)                      // 4-bit version header
	return base64.StdEncoding.EncodeToString(b), nil // standard base64, not urlsafe
}

// FISResult holds the Firebase Installation auth token, refresh token, FID, and
// the token expiry in seconds.
type FISResult struct {
	Token, RefreshToken, FID string
	ExpiresIn                int
}

// InstallFIS creates a Firebase installation. firebaseAppID is the Firebase appId
// ("1:NNN:android:..."), not the GCM subtype returned by Register3.
func InstallFIS(ctx context.Context, h *http.Client, endpoint, apiKey, firebaseAppID string, retries int) (FISResult, error) {
	fid, err := newFID()
	if err != nil {
		return FISResult{}, err
	}
	body, _ := json.Marshal(map[string]string{
		"appId": firebaseAppID, "authVersion": "FIS_v2", "fid": fid, "sdkVersion": "w:0.6.6",
	})
	xfc := base64.StdEncoding.EncodeToString([]byte(`{"heartbeats":[],"version":2}`))
	var lastErr error
	for attempt := 0; attempt < retries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Second)
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
		if e != nil {
			lastErr = e
			continue
		}
		req.Header.Set("x-firebase-client", xfc)
		req.Header.Set("x-goog-api-key", apiKey)
		req.Header.Set("Content-Type", "application/json")
		resp, e := h.Do(req)
		if e != nil {
			lastErr = e
			continue
		}
		raw, e := io.ReadAll(resp.Body)
		if e != nil {
			resp.Body.Close()
			lastErr = e
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("fis: status %d: %s", resp.StatusCode, raw)
			continue
		}
		var out struct {
			Name         string `json:"name"`
			FID          string `json:"fid"`
			RefreshToken string `json:"refreshToken"`
			AuthToken    struct {
				Token     string `json:"token"`
				ExpiresIn string `json:"expiresIn"`
			} `json:"authToken"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			lastErr = err
			continue
		}
		exp, _ := strconv.Atoi(strings.TrimSuffix(out.AuthToken.ExpiresIn, "s"))
		return FISResult{Token: out.AuthToken.Token, RefreshToken: out.RefreshToken, FID: fid, ExpiresIn: exp}, nil
	}
	return FISResult{}, lastErr
}

// buildFCMBody omits applicationPubKey when vapidKey is empty or equals the GCM server key.
func buildFCMBody(endpoint, p256dh, auth, vapidKey string) []byte {
	web := map[string]any{"auth": auth, "endpoint": endpoint, "p256dh": p256dh}
	if vapidKey != "" && vapidKey != gcmServerKey {
		web["applicationPubKey"] = vapidKey
	}
	b, _ := json.Marshal(map[string]any{"web": web})
	return b
}

// RegisterFCM binds the web-push subscription and returns the raw registration JSON.
func RegisterFCM(ctx context.Context, h *http.Client, endpoint, apiKey, installToken, gcmToken, p256dh, auth, vapidKey string, retries int) (map[string]any, error) {
	body := buildFCMBody("https://fcm.googleapis.com/fcm/send/"+gcmToken, p256dh, auth, vapidKey)
	var lastErr error
	for attempt := 0; attempt < retries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Second)
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
		if e != nil {
			lastErr = e
			continue
		}
		req.Header.Set("x-goog-api-key", apiKey)
		req.Header.Set("x-goog-firebase-installations-auth", installToken)
		req.Header.Set("Content-Type", "application/json")
		resp, e := h.Do(req)
		if e != nil {
			lastErr = e
			continue
		}
		raw, e := io.ReadAll(resp.Body)
		if e != nil {
			resp.Body.Close()
			lastErr = e
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("fcm-reg: status %d: %s", resp.StatusCode, raw)
			continue
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			lastErr = err
			continue
		}
		return out, nil
	}
	return nil, lastErr
}

// RefreshInstallToken regenerates the FIS auth token without a full re-registration.
// installationsEndpoint is the ".../v1/projects/{project}/installations" URL; this
// appends "/{fid}/authTokens:generate". The std-base64 FID can contain '/' and '+',
// so it is path-escaped.
func RefreshInstallToken(ctx context.Context, h *http.Client, installationsEndpoint, apiKey, fid, refreshToken string) (token string, expiresIn int, err error) {
	reqURL := fmt.Sprintf("%s/%s/authTokens:generate", strings.TrimRight(installationsEndpoint, "/"), url.PathEscape(fid))
	body, _ := json.Marshal(map[string]string{"installation": "{}"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, strings.NewReader(string(body)))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "FIS_v2 "+refreshToken)
	req.Header.Set("x-goog-api-key", apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("fis-refresh: status %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		Token     string `json:"token"`
		ExpiresIn string `json:"expiresIn"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", 0, err
	}
	exp, _ := strconv.Atoi(strings.TrimSuffix(out.ExpiresIn, "s"))
	return out.Token, exp, nil
}
