package fcmrecv

import "log/slog"

type KeyMaterial struct {
	Public  string `json:"public"`
	Private string `json:"private"`
	Secret  string `json:"secret"`
}

type GCMIdentity struct {
	Token         string `json:"token"`
	AppID         string `json:"app_id"`
	AndroidID     uint64 `json:"android_id"`
	SecurityToken uint64 `json:"security_token"`
}

type InstallationRecord struct {
	Token        string `json:"token"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	FID          string `json:"fid"`
	CreatedAt    int64  `json:"created_at"`
}

type FCMRecord struct {
	Registration map[string]any     `json:"registration"`
	Installation InstallationRecord `json:"installation"`
}

type ConfigSnapshot struct {
	BundleID  string `json:"bundle_id"`
	ProjectID string `json:"project_id"`
	VAPIDKey  string `json:"vapid_key"`
}

type Credentials struct {
	Keys          KeyMaterial    `json:"keys"`
	GCM           GCMIdentity    `json:"gcm"`
	FCM           FCMRecord      `json:"fcm"`
	Config        ConfigSnapshot `json:"config"`
	PersistentIDs []string       `json:"persistent_ids,omitempty"`
}

func (c Credentials) FCMToken() string {
	if c.FCM.Registration == nil {
		return ""
	}
	t, _ := c.FCM.Registration["token"].(string)
	return t
}

func redact(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return "****"
	}
	return "****" + s[len(s)-4:]
}

func (k KeyMaterial) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("public", redact(k.Public)),
		slog.String("private", "REDACTED"),
		slog.String("secret", "REDACTED"),
	)
}

func (g GCMIdentity) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("token", redact(g.Token)),
		slog.String("app_id", g.AppID),
		slog.Uint64("android_id", g.AndroidID),
		slog.String("security_token", "REDACTED"),
	)
}

func (r InstallationRecord) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("token", "REDACTED"),
		slog.String("refresh_token", "REDACTED"),
		slog.String("fid", redact(r.FID)),
		slog.Int("expires_in", r.ExpiresIn),
		slog.Int64("created_at", r.CreatedAt),
	)
}

func (f FCMRecord) LogValue() slog.Value {
	tok, _ := f.Registration["token"].(string)
	return slog.GroupValue(
		slog.String("registration_token", redact(tok)),
		slog.Any("installation", f.Installation),
	)
}

func (c Credentials) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Any("keys", c.Keys),
		slog.Any("gcm", c.GCM),
		slog.Any("fcm", c.FCM),
		slog.Int("persistent_ids", len(c.PersistentIDs)),
	)
}
