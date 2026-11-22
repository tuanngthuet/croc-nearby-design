package savedpeer

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/schollz/croc/v11/src/crypt"
	"strconv"
	"time"
)

type Envelope struct {
	RequestID  string `json:"request_id"`
	PairID     string `json:"pair_id"`
	From       string `json:"from"`
	To         string `json:"to"`
	State      string `json:"state"`
	Ciphertext string `json:"ciphertext"`
	Proof      string `json:"proof,omitempty"`
}
type Notice struct {
	RoomStep        int64    `json:"room_step,omitempty"`
	Aliases         []string `json:"aliases,omitempty"`
	ProfileRevision uint64   `json:"profile_revision,omitempty"`
	Kind            string   `json:"kind,omitempty"`
	Labels          []string `json:"labels,omitempty"`
	RequestID       string   `json:"request_id"`
	PairID          string   `json:"pair_id"`
	From            string   `json:"from"`
	To              string   `json:"to"`
	State           string   `json:"state"`
	Expires         int64    `json:"expires"`
	Name            string   `json:"name,omitempty"`
	Files           int      `json:"files,omitempty"`
	Bytes           int64    `json:"bytes,omitempty"`
	Relay           int      `json:"relay"`
	Token           string   `json:"push_token,omitempty"`
	Platform        string   `json:"push_platform,omitempty"`
	Proof           string   `json:"proof,omitempty"`
}

func noticeKey(key []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("croc/saved-peer/fcm/v2"))
	return h.Sum(nil)
}
func Packet(p Peer, n Notice) (map[string]string, error) {
	raw, err := json.Marshal(n)
	if err != nil {
		return nil, err
	}
	sealed, err := crypt.Encrypt(raw, noticeKey(p.Key))
	if err != nil {
		return nil, err
	}
	e := Envelope{RequestID: n.RequestID, PairID: n.PairID, From: n.From, To: n.To, State: n.State, Ciphertext: base64.StdEncoding.EncodeToString(sealed)}
	out, _ := json.Marshal(e)
	if len(out) > 3400 {
		return nil, errors.New("FCM control message too large")
	}
	return map[string]string{"croc": string(out)}, nil
}
func OpenNotice(p Peer, e Envelope) (Notice, error) {
	var n Notice
	raw, err := base64.StdEncoding.DecodeString(e.Ciphertext)
	if err != nil || len(raw) > 4096 {
		return n, errors.New("invalid FCM envelope")
	}
	raw, err = crypt.Decrypt(raw, noticeKey(p.Key))
	if err != nil {
		return n, errors.New("FCM control authentication failed")
	}
	if json.Unmarshal(raw, &n) != nil || len(n.RequestID) != 36 || n.PairID != p.PairID || n.RequestID != e.RequestID || n.From != e.From || n.To != e.To || n.State != e.State || (!(n.Expires == 0 && (n.State == "revoked" || n.State == "delivered" || n.State == "receipt_ack" || n.State == "profile" || n.State == "profile_ack")) && (n.Expires < time.Now().Unix() || n.Expires > time.Now().Add(25*time.Hour).Unix())) || len(n.Token) > 2048 {
		return n, errors.New("FCM request binding mismatch")
	}
	return n, nil
}
func Room(p Peer, request string, step ...int64) string {
	h := hmac.New(sha256.New, p.Key)
	if len(step) > 0 {
		h.Write([]byte("croc/saved-peer/room/v3/" + p.PairID + "/" + strconv.FormatInt(step[0], 10) + "/" + request))
	} else {
		h.Write([]byte("croc/saved-peer/room/v2/" + p.PairID + "/" + request))
	}
	return hex.EncodeToString(h.Sum(nil))
}
