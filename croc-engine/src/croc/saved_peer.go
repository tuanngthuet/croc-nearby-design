package croc

import (
	"bytes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/schollz/croc/v11/src/comm"
	"github.com/schollz/croc/v11/src/message"
	"github.com/schollz/croc/v11/src/savedkey"
)

const SavedDeviceFeature = "saved-device-key-v3"
const savedMetadataType message.Type = "app-device-metadata"
const savedAckType message.Type = "app-device-ack"

// A resumed session also authenticates Croc's existing local-endpoint probe
// with its saved key, without introducing another password exchange.
func (c *Client) savedLocalProbeKey() []byte {
	r := c.Options.SavedResume
	if r == nil {
		return nil
	}
	h := hmac.New(sha256.New, r.Key)
	h.Write([]byte("croc/saved-peer/local-probe/v1/" + r.PairID + "/" + r.RequestID + "/" + r.Room))
	return h.Sum(nil)
}

type SavedIdentity struct {
	Aliases         []string           `json:"aliases,omitempty"`
	ProfileRevision uint64             `json:"profile_revision,omitempty"`
	Token           string             `json:"push_token,omitempty"`
	Platform        string             `json:"push_platform,omitempty"`
	ID              string             `json:"device_id"`
	Name            string             `json:"device_name"`
	PublicKey       []byte             `json:"identity_public_key"`
	PrivateKey      ed25519.PrivateKey `json:"-"`
}
type SavedPeerMetadata struct {
	Version   int           `json:"version"`
	PairID    string        `json:"pair_id"`
	KeyID     string        `json:"key_id"`
	OwnerID   string        `json:"owner_id"`
	Identity  SavedIdentity `json:"identity"`
	Signature []byte        `json:"signature,omitempty"`
}

func (m SavedPeerMetadata) signingBytes() []byte {
	m.Signature = nil
	b, _ := json.Marshal(m)
	return append([]byte("croc/saved-peer/metadata/v1/"), b...)
}
func (m SavedPeerMetadata) Validate() error {
	if len(m.Identity.Aliases) > 8 {
		return errors.New("too many prior device identities")
	}
	for _, alias := range m.Identity.Aliases {
		if len(alias) != 36 {
			return errors.New("invalid prior device identity")
		}
	}
	if m.Version != 1 || len(m.PairID) != 64 || len(m.KeyID) != 64 || len(m.Identity.ID) != 36 || len(m.Identity.Name) == 0 || len(m.Identity.Name) > 192 || len(m.Identity.Token) > 2048 || len(m.Identity.Platform) > 16 || len(m.OwnerID) != 36 || len(m.Identity.PublicKey) != ed25519.PublicKeySize || !ed25519.Verify(m.Identity.PublicKey, m.signingBytes(), m.Signature) {
		return errors.New("invalid saved-peer metadata")
	}
	return nil
}

type SavedPairResult struct {
	Peer SavedPeerMetadata
	Key  []byte // Never serialized into events or history.
}

// SavedResume is supplied only from a locally stored pair and an authenticated,
// authenticated Croc control invitation. Its fresh UUID binds each record session.
type SavedResume struct {
	PeerAliases   []string
	Key           []byte
	PairID        string
	OwnerID       string
	PeerID        string
	PeerPublicKey []byte
	Room          string
	RequestID     string
}
type savedPeerState struct {
	finished  bool
	enabled   bool
	mu        sync.Mutex
	lanes     map[byte]cipher.AEAD
	direction byte
	binding   string
	status    string
	once      sync.Once
}

func savedID(key []byte, label string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("croc/saved-peer/" + label))
	return hex.EncodeToString(h.Sum(nil))
}
func (c *Client) SavedPairStatus() string {
	if c.savedPeer.status == "" {
		return "croc_original"
	}
	return c.savedPeer.status
}
func (c *Client) savedRecordCipher(lane byte) (cipher.AEAD, error) {
	c.savedPeer.mu.Lock()
	defer c.savedPeer.mu.Unlock()
	if a := c.savedPeer.lanes[lane]; a != nil {
		return a, nil
	}
	a, err := savedkey.New(c.Key, c.savedPeer.direction, lane, c.savedPeer.binding)
	if err == nil {
		c.savedPeer.lanes[lane] = a
	}
	return a, err
}
func (c *Client) installSavedCipher(resume *SavedResume) error {
	c.savedPeer.lanes = make(map[byte]cipher.AEAD)
	c.savedPeer.direction = 1
	if c.Options.IsSender {
		c.savedPeer.direction = 0
	}
	c.savedPeer.binding = savedID(c.Key, "pair")
	if resume != nil {
		c.savedPeer.binding = resume.PairID + "/" + resume.RequestID
		c.savedPeer.direction = 1
		if savedIdentityOwns(*c.Options.SavedIdentity, resume.OwnerID) {
			c.savedPeer.direction = 0
		}
		c.savedPeer.status = "saved_device"
	} else {
		c.savedPeer.status = "pairing_pending"
	}
	a, err := c.savedRecordCipher(0)
	if err != nil {
		return err
	}
	c.connection(0).SetMessageCipher(a)
	c.dataAEAD = a
	return nil
}
func (c *Client) savedDataCipher(conn *comm.Comm) cipher.AEAD {
	if !c.savedPeer.enabled {
		return c.dataAEAD
	}
	for i := 1; i < 16; i++ {
		if c.connection(i) == conn {
			a, err := c.savedRecordCipher(byte(i))
			if err == nil {
				return a
			}
			break
		}
	}
	return nil
}
func (c *Client) savedMetadata() SavedPeerMetadata {
	owner := c.Options.SavedIdentity.ID
	if !c.Options.IsSender {
		owner = ""
	}
	m := SavedPeerMetadata{Version: 1, PairID: savedID(c.Key, "pair"), KeyID: savedID(c.Key, "key-id"), OwnerID: owner, Identity: *c.Options.SavedIdentity}
	m.Signature = ed25519.Sign(c.Options.SavedIdentity.PrivateKey, m.signingBytes())
	return m
}
func (c *Client) pairRead() (message.Message, error) {
	raw, err := c.connection(0).ReceiveWithDeadlineLimit(time.Now().Add(10*time.Second), 16<<10)
	if err != nil {
		return message.Message{}, err
	}
	m, err := message.DecodeWithCipher(c.Key, raw, c.connection(0).MessageCipher())
	if err == nil && m.Type == message.TypeFinished {
		c.savedPeer.finished = true
	}
	return m, err
}
func (c *Client) pairSend(kind message.Type, body []byte) error {
	return message.Send(c.connection(0), c.Key, message.Message{Type: kind, Version: 1, Bytes: body})
}

// Called by the control owner after payload integrity checks and before the
// ordinary finished message. The legacy peer path never enters this exchange.
func (c *Client) exchangeSavedMetadata(first *message.Message) {
	c.savedPeer.once.Do(func() {
		err := c.exchangeSavedMetadataOnce(first)
		if err != nil {
			c.savedPeer.status = "pairing_incomplete"
			if c.Options.OnSavedPairError != nil {
				c.Options.OnSavedPairError(errors.New("device metadata was not confirmed"))
			}
		}
	})
}
func (c *Client) exchangeSavedMetadataOnce(first *message.Message) error {
	local := c.savedMetadata()
	// Receiver learns the canonical owner from the sender's signed metadata.
	if !c.Options.IsSender && first == nil {
		// The initial receiver announces a request without publishing unsigned identity.
		if err := c.pairSend(savedMetadataType, nil); err != nil {
			return err
		}
		m, err := c.pairRead()
		if err != nil {
			return err
		}
		first = &m
	}
	if c.Options.IsSender {
		raw, _ := json.Marshal(local)
		if err := c.pairSend(savedMetadataType, raw); err != nil {
			return err
		}
		m, err := c.pairRead()
		if err != nil {
			return err
		}
		first = &m
	}
	if first == nil || first.Type != savedMetadataType || first.Version != 1 {
		return errors.New("unexpected saved-peer message")
	}
	var peer SavedPeerMetadata
	if err := json.Unmarshal(first.Bytes, &peer); err != nil {
		return err
	}
	if err := peer.Validate(); err != nil {
		return err
	}
	if peer.PairID != local.PairID || peer.KeyID != local.KeyID || peer.Identity.ID == local.Identity.ID {
		return errors.New("saved-peer transcript mismatch")
	}
	if c.Options.IsSender {
		if peer.OwnerID != local.Identity.ID {
			return errors.New("saved-peer owner mismatch")
		}
	} else {
		if peer.OwnerID != peer.Identity.ID {
			return errors.New("saved-peer owner mismatch")
		}
		local.OwnerID = peer.Identity.ID
		local.Signature = ed25519.Sign(c.Options.SavedIdentity.PrivateKey, local.signingBytes())
		raw, _ := json.Marshal(local)
		if err := c.pairSend(savedMetadataType, raw); err != nil {
			return err
		}
	}
	result := SavedPairResult{Peer: peer, Key: append([]byte(nil), c.Key...)}
	if c.Options.OnSavedPair != nil {
		if err := c.Options.OnSavedPair("pending", result); err != nil {
			return err
		}
	}
	peerDigest := sha256.Sum256(peer.signingBytes())
	if err := c.pairSend(savedAckType, peerDigest[:]); err != nil {
		return err
	}
	ack, err := c.pairRead()
	if err != nil {
		return err
	}
	localDigest := sha256.Sum256(local.signingBytes())
	if ack.Type != savedAckType || ack.Version != 1 || !hmac.Equal(ack.Bytes, localDigest[:]) {
		return errors.New("saved-peer ACK mismatch")
	}
	if c.Options.OnSavedPair != nil {
		if err := c.Options.OnSavedPair("confirmed", result); err != nil {
			return err
		}
	}
	c.savedPeer.status = "app_paired"
	return nil
}
func (c *Client) validateSavedOptions() error {
	if id := c.Options.SavedIdentity; id != nil {
		if len(id.ID) != 36 || len(id.Name) == 0 || len(id.Name) > 192 || len(id.PrivateKey) != 64 || !bytes.Equal(id.PublicKey, id.PrivateKey.Public().(ed25519.PublicKey)) {
			return errors.New("invalid local saved-device identity")
		}
	}
	if r := c.Options.SavedResume; r != nil {
		if c.Options.SavedIdentity == nil || len(r.Key) != 32 || len(r.PairID) != 64 || len(r.Room) != 64 || len(r.RequestID) != 36 || len(r.PeerPublicKey) != 32 || len(r.PeerID) != 36 || len(r.OwnerID) != 36 {
			return fmt.Errorf("invalid saved-device invitation")
		}
		if r.OwnerID != r.PeerID && !savedAliasContains(r.PeerAliases, r.OwnerID) && !savedIdentityOwns(*c.Options.SavedIdentity, r.OwnerID) {
			return errors.New("invalid saved-device owner")
		}
	}
	return nil
}

func savedAliasContains(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
func savedIdentityOwns(id SavedIdentity, owner string) bool {
	return id.ID == owner || savedAliasContains(id.Aliases, owner)
}
