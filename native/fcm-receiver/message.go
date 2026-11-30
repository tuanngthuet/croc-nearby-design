package fcmrecv

import (
	"encoding/base64"
	"strings"
)

type Message struct {
	PersistentID string
	AppData      map[string]string
	Data         map[string]any
	Raw          []byte
	Context      any
}

// pickEncoding distinguishes the two Web Push content encodings by their
// markers. The draft-03 "aesgcm" path carries the salt and sender key in
// separate crypto-key/encryption app_data headers; "aes128gcm" packs them into
// a binary header at the front of raw_data and so has neither.
func pickEncoding(appData map[string]string) string {
	_, hasKey := appData["crypto-key"]
	_, hasEnc := appData["encryption"]
	if hasKey && hasEnc {
		return "aesgcm"
	}
	return "aes128gcm"
}

// paramValue pulls the value of a named param ("dh", "salt", ...) out of a
// header that may be a single "name=value" or a semicolon/comma list of them.
// The value is base64url with no padding.
func paramValue(header, name string) string {
	prefix := name + "="
	for _, part := range strings.FieldsFunc(header, func(r rune) bool { return r == ';' || r == ',' }) {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, prefix); ok {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

// dhValue is the sender ephemeral public key from a crypto-key header.
func dhValue(appData map[string]string) ([]byte, error) {
	return decodePushBase64(paramValue(appData["crypto-key"], "dh"))
}

// saltValue is the 16-byte salt from an encryption header.
func saltValue(appData map[string]string) ([]byte, error) {
	return decodePushBase64(paramValue(appData["encryption"], "salt"))
}

// FCM currently sends padded header parameters as well as unpadded base64url.
// Preserve URL alphabet checks while accepting either legal padding form.
func decodePushBase64(value string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(value, "="))
}
