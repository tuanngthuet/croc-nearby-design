package fcmrecv

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestFCMHeaderPaddingAndQuotes(t *testing.T) {
	salt := bytes.Repeat([]byte{0xfb}, 16)
	public := append([]byte{4}, bytes.Repeat([]byte{0xff}, 64)...)
	for _, encoding := range []*base64.Encoding{base64.URLEncoding, base64.RawURLEncoding} {
		for _, quote := range []string{"", `"`} {
			headers := map[string]string{"encryption": "salt=" + quote + encoding.EncodeToString(salt) + quote + ";rs=4096", "crypto-key": "dh=" + quote + encoding.EncodeToString(public) + quote}
			got, err := saltValue(headers)
			if err != nil || !bytes.Equal(got, salt) {
				t.Fatal("FCM salt rejected", err)
			}
			got, err = dhValue(headers)
			if err != nil || !bytes.Equal(got, public) {
				t.Fatal("FCM public key rejected", err)
			}
		}
	}
	if _, err := saltValue(map[string]string{"encryption": "salt=not*base64"}); err == nil {
		t.Fatal("invalid header accepted")
	}
}
