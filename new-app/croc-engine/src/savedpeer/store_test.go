package savedpeer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"github.com/schollz/croc/v11/src/croc"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testPair(t *testing.T) (*Store, *Store, Peer, Peer) {
	t.Helper()
	a, e := Open(t.TempDir(), "A", Binding("same OS user"), nil)
	if e != nil {
		t.Fatal(e)
	}
	b, e := Open(t.TempDir(), "B", Binding("B OS user"), nil)
	if e != nil {
		t.Fatal(e)
	}
	key := make([]byte, 32)
	rand.Read(key)
	pair := Binding(string(key))
	ai, bi := a.Identity(), b.Identity()
	save := func(s *Store, other croc.SavedIdentity) {
		m := croc.SavedPeerMetadata{Version: 1, PairID: pair, KeyID: Binding("key"), OwnerID: ai.ID, Identity: other}
		raw, _ := json.Marshal(m)
		m.Signature = ed25519.Sign(other.PrivateKey, append([]byte("croc/saved-peer/metadata/v1/"), raw...))
		if e := s.SavePair("confirmed", croc.SavedPairResult{Peer: m, Key: key}); e != nil {
			t.Fatal(e)
		}
	}
	save(a, bi)
	save(b, ai)
	ap, _ := a.Peer(bi.ID)
	bp, _ := b.Peer(ai.ID)
	return a, b, ap, bp
}
func TestEncryptedProfileBackupAndRevocation(t *testing.T) {
	a, _, p, _ := testPair(t)
	disk, _ := os.ReadFile(filepath.Join(a.dir, "state.enc"))
	if bytes.Contains(disk, p.Key) || bytes.Contains(disk, []byte(p.ID)) {
		t.Fatal("secret/profile written in clear")
	}
	backup, err := a.Backup("correct-password")
	if err != nil {
		t.Fatal(err)
	}
	original := a.Identity().ID
	if err = a.Restore("wrong-password", backup); err == nil || a.Identity().ID != original {
		t.Fatal("failed restore modified profile")
	}
	other, _ := Open(t.TempDir(), "wrong device", Binding("other OS"), nil)
	if err = other.Restore("correct-password", backup); err == nil {
		t.Fatal("foreign-machine backup accepted")
	}
	if err = a.Forget(p.ID); err != nil {
		t.Fatal(err)
	}
	if err = a.Restore("correct-password", backup); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Peer(p.ID); err == nil {
		t.Fatal("backup resurrected revoked pair")
	}
	fresh, _ := Open(t.TempDir(), "reinstalled", Binding("same OS user"), nil)
	if err = fresh.Restore("correct-password", backup); err != nil || fresh.Identity().ID != original {
		t.Fatal("same-machine UUID/key restore failed", err)
	}
}

func TestFCMControlBindingAndExpiry(t *testing.T) {
	a, b, ap, bp := testPair(t)
	notice := Notice{RequestID: UUID(), PairID: ap.PairID, From: a.Identity().ID, To: b.Identity().ID, State: "offered", Expires: time.Now().Add(time.Hour).Unix()}
	data, err := Packet(ap, notice)
	if err != nil {
		t.Fatal(err)
	}
	var envelope Envelope
	if err = json.Unmarshal([]byte(data["croc"]), &envelope); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenNotice(bp, envelope); err != nil {
		t.Fatal(err)
	}
	changed := envelope
	changed.To = UUID()
	if _, err = OpenNotice(bp, changed); err == nil {
		t.Fatal("recipient binding could be changed")
	}
	changed = envelope
	changed.Ciphertext = "forged"
	if _, err = OpenNotice(bp, changed); err == nil {
		t.Fatal("forged control accepted")
	}
	notice.Expires = time.Now().Add(-time.Hour).Unix()
	data, err = Packet(ap, notice)
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal([]byte(data["croc"]), &envelope)
	if _, err = OpenNotice(bp, envelope); err == nil {
		t.Fatal("expired invitation accepted")
	}
	notice.State = "revoked"
	notice.Expires = 0
	data, err = Packet(ap, notice)
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal([]byte(data["croc"]), &envelope)
	if _, err = OpenNotice(bp, envelope); err != nil {
		t.Fatal("durable offline revocation was expired", err)
	}
}

func TestProfileUpdatesIgnoreOlderNamesAndKeepPairKey(t *testing.T) {
	a, _, p, _ := testPair(t)
	newID := OSUUID(Binding("migrated peer OS"))
	updated, err := a.ApplyProfile(p, newID, "New name", []string{p.ID}, p.ProfileRevision+2)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != newID || updated.OwnerID != p.OwnerID || !bytes.Equal(updated.Key, p.Key) {
		t.Fatal("profile migration replaced the authenticated pair key")
	}
	updated, err = a.ApplyProfile(updated, p.ID, "Stale name", []string{newID}, p.ProfileRevision+1)
	if err != nil || updated.ID != newID || updated.Name != "New name" {
		t.Fatal("older notice rolled back a newer device profile", err)
	}
	if _, err = a.ApplyProfile(updated, newID, "Invalid", []string{"invalid"}, p.ProfileRevision+3); err == nil {
		t.Fatal("accepted malformed prior identity")
	}
	still, err := a.Peer(newID)
	if err != nil || still.Name != "New name" {
		t.Fatal("invalid update changed the saved profile", err)
	}
}

func TestOSUUIDAndLegacyIdentityMigration(t *testing.T) {
	binding := Binding("stable OS user")
	a, err := Open(t.TempDir(), "A", binding, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(t.TempDir(), "Another name", binding, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Identity().ID != b.Identity().ID || a.Identity().ID == OSUUID(Binding("other OS")) {
		t.Fatal("UUID is not scoped to OS identity")
	}
	original := a.Identity().ID
	if err = a.Rename("Renamed device"); err != nil {
		t.Fatal(err)
	}
	if a.Identity().ID != original {
		t.Fatal("rename changed UUID")
	}
	a.mu.Lock()
	legacy := UUID()
	a.state.ID = legacy
	err = a.persist()
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Open(a.dir, "OS default name", binding, nil)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Identity().ID != original || !containsID(restored.Identity().Aliases, legacy) || restored.Identity().Name != "Renamed device" {
		t.Fatal("legacy UUID or custom name not migrated")
	}
}
