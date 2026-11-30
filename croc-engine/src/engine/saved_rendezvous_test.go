package engine

import (
	"github.com/schollz/croc/v11/src/savedpeer"
	"strings"
	"testing"
	"time"
)

func TestSavedInvitationDeadlinesAndStaleAttempts(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		timeout      time.Duration
		responded    bool
		winner       string
	}{
		{"offline", "offline", 30 * time.Second, false, ""}, {"incomplete", "handshake_timeout", 30 * time.Second, true, ""}, {"room", "room_timeout", 40 * time.Second, true, "fcm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := New()
			defer e.Shutdown()
			if err := e.EnableSavedDevices(t.TempDir(), "timer", "timer OS", nil); err != nil {
				t.Fatal(err)
			}
			now := time.Now().Add(time.Hour)
			pair := strings.Repeat("a", 64)
			request := savedpeer.UUID()
			h := newSavedHandshake(now)
			h.responded = tc.responded
			h.signaledBy = tc.winner
			h.connecting = now
			e.saved.mu.Lock()
			e.saved.handshakes[pair] = h
			e.saved.jobs[request] = &savedJob{RequestID: request, State: "offered", Notice: savedpeer.Notice{PairID: pair, Expires: now.Add(time.Hour).Unix()}}
			e.saved.mu.Unlock()
			e.expireSavedInvitations(now.Add(tc.timeout - time.Nanosecond))
			e.saved.mu.Lock()
			before := e.saved.jobs[request].State
			e.saved.mu.Unlock()
			if before != "offered" {
				t.Fatal("failed before deadline")
			}
			e.expireSavedInvitations(now.Add(tc.timeout))
			e.saved.mu.Lock()
			j := *e.saved.jobs[request]
			fresh := newSavedHandshake(now.Add(time.Minute))
			e.saved.handshakes[pair] = fresh
			e.saved.mu.Unlock()
			if j.State != "failed" || j.FailureReason != tc.reason {
				t.Fatal("wrong timeout result", j.State, j.FailureReason)
			}
			e.failSavedInvitation(pair, "offline", h)
			e.saved.mu.Lock()
			alive := e.saved.handshakes[pair] == fresh
			e.saved.mu.Unlock()
			if !alive {
				t.Fatal("stale attempt cancelled a retry")
			}
		})
	}
}

func TestSavedFileWaitsUseSeparateThirtyAndFortySecondClocks(t *testing.T) {
	e := New()
	defer e.Shutdown()
	if err := e.EnableSavedDevices(t.TempDir(), "wait", "wait OS", nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Hour)
	for _, tc := range []struct {
		id, state, reason string
		timeout           time.Duration
		peerReady         bool
	}{
		{"no-ready", "offered", "offline", 30 * time.Second, false},
		{"no-peer", "started", "room_timeout", 40 * time.Second, false},
		{"transferring", "started", "", 40 * time.Second, true},
	} {
		e.saved.mu.Lock()
		e.saved.jobs[tc.id] = &savedJob{RequestID: tc.id, State: tc.state, FirstSentAt: now.UnixMilli(), WaitStartedAt: now.UnixMilli(), PeerReady: tc.peerReady}
		e.saved.mu.Unlock()
		e.expireSavedFileWaits(now.Add(tc.timeout - time.Millisecond))
		e.saved.mu.Lock()
		before := e.saved.jobs[tc.id].State
		e.saved.mu.Unlock()
		if before != tc.state {
			t.Fatal("file wait expired early")
		}
		e.expireSavedFileWaits(now.Add(tc.timeout))
		e.saved.mu.Lock()
		after := *e.saved.jobs[tc.id]
		e.saved.mu.Unlock()
		if tc.reason != "" && (after.State != "failed" || after.FailureReason != tc.reason) {
			t.Fatal("wrong wait reason", after.State, after.FailureReason)
		}
		if tc.peerReady && after.State != "started" {
			t.Fatal("active file transfer was given a total-duration limit")
		}
	}
}

func TestSavedStartupDoesNotDeliverOldOfflineInvitations(t *testing.T) {
	dir := t.TempDir()
	a := New()
	if err := a.EnableSavedDevices(dir, "old", "old OS", nil); err != nil {
		t.Fatal(err)
	}
	request := savedpeer.UUID()
	job := savedJob{RequestID: request, State: "offered", CreatedAt: time.Now().Add(-time.Hour).UnixMilli()}
	if err := a.savedStore().SaveJob(request, &job); err != nil {
		t.Fatal(err)
	}
	if err := a.savedStore().Queue(savedpeer.PendingPush{ID: request + "/offered"}); err != nil {
		t.Fatal(err)
	}
	a.Shutdown()
	b := New()
	defer b.Shutdown()
	if err := b.EnableSavedDevices(dir, "old", "old OS", nil); err != nil {
		t.Fatal(err)
	}
	b.saved.mu.Lock()
	restored := *b.saved.jobs[request]
	b.saved.mu.Unlock()
	if restored.State != "failed" || restored.FailureReason != "offline" {
		t.Fatal("old invitation was not retired")
	}
	for _, pending := range b.savedStore().Pending() {
		if pending.ID == request+"/offered" {
			t.Fatal("old invitation could be delivered after restart")
		}
	}
}
