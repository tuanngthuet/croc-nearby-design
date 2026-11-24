package fcmrecv

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/cpz/firebase_recv/internal/checkin"
	"github.com/cpz/firebase_recv/internal/ece"
	"github.com/cpz/firebase_recv/internal/keys"
	"github.com/cpz/firebase_recv/internal/mcs"
	"github.com/cpz/firebase_recv/internal/register"
)

type RunState int

const (
	StateCreated RunState = iota
	StateStartingTasks
	StateStartingConnection
	StateStartingLogin
	StateStarted
	StateResetting
	StateStopping
	StateStopped
)

// installTokenSkew is subtracted from the install-token lifetime so a token that
// is about to expire is refreshed/re-minted before it actually lapses.
const installTokenSkew = 5 * time.Minute

type Option func(*Client)

type Client struct {
	cfg Config
	tun Tunables
	log *slog.Logger

	store        CredentialStore
	http         *http.Client
	httpInjected bool

	// dial returns the raw MCS transport. Tests swap it for a net.Pipe.
	dial func(ctx context.Context, addr string) (net.Conn, error)

	checkinURL   string
	register3URL string
	fisFmt       string
	fcmRegFmt    string

	msgCh chan Message

	mu    sync.Mutex
	state RunState

	seededPIDs []string
	cbContext  any
	onMessage  func(Message) error
	onCreds    func(*Credentials)
	creds      *Credentials
}

func New(cfg Config, opts ...Option) (*Client, error) {
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	c := &Client{
		cfg:          cfg,
		tun:          defaultTunables(),
		log:          slog.Default(),
		store:        nil,
		dial:         mcs.Dial,
		checkinURL:   HostCheckin,
		register3URL: HostRegister3,
		fisFmt:       HostFIS,
		fcmRegFmt:    HostFCMReg,
		msgCh:        make(chan Message, 64),
		state:        StateCreated,
	}
	for _, opt := range opts {
		opt(c)
	}
	if !c.httpInjected {
		c.http = &http.Client{Timeout: c.tun.HTTPTimeout}
	}
	return c, nil
}

func (c *Client) fisURL() string    { return fmt.Sprintf(c.fisFmt, c.cfg.ProjectID) }
func (c *Client) fcmRegURL() string { return fmt.Sprintf(c.fcmRegFmt, c.cfg.ProjectID) }

func (c *Client) setState(s RunState) {
	c.mu.Lock()
	c.state = s
	c.mu.Unlock()
}

func (c *Client) State() RunState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

func (c *Client) Started() bool { return c.State() == StateStarted }

func (c *Client) Messages() <-chan Message { return c.msgCh }

func installTokenValid(r InstallationRecord, now time.Time) bool {
	if r.ExpiresIn <= 0 {
		return false
	}
	expiry := r.CreatedAt + int64(r.ExpiresIn) - int64(installTokenSkew/time.Second)
	return now.Unix() < expiry
}

// httpRetries is the number of attempts the one-shot registration HTTP calls
// make. ConnectionRetry doubles as the reconnect budget, where zero (give up
// after the first try) is valid; for a one-shot call zero would run the loop no
// times and hand back empty data, so it floors at one real attempt.
func (c *Client) httpRetries() int {
	if c.tun.ConnectionRetry < 1 {
		return 1
	}
	return c.tun.ConnectionRetry
}

// Register loads or mints credentials. With a valid stored install token it does
// a check-in only and reuses everything; near expiry it tries an install-token
// refresh and otherwise falls back to a full re-registration.
func (c *Client) Register(ctx context.Context) (*Credentials, error) {
	retries := c.httpRetries()

	var stored *Credentials
	if c.store != nil {
		loaded, err := c.store.Load(ctx)
		if err != nil {
			return nil, err
		}
		stored = loaded
	}

	if stored != nil && stored.GCM.AndroidID != 0 {
		if installTokenValid(stored.FCM.Installation, time.Now()) {
			if _, _, err := checkin.New(c.http, c.checkinURL, retries).Do(ctx, stored.GCM.AndroidID, stored.GCM.SecurityToken); err == nil {
				c.creds = stored
				return stored, nil
			}
			// check-in failed; fall through to a fresh registration
		} else {
			tok, exp, err := register.RefreshInstallToken(ctx, c.http, c.fisURL(), c.cfg.APIKey, stored.FCM.Installation.FID, stored.FCM.Installation.RefreshToken)
			if err == nil {
				stored.FCM.Installation.Token = tok
				stored.FCM.Installation.ExpiresIn = exp
				stored.FCM.Installation.CreatedAt = time.Now().Unix()
				if c.store != nil {
					if err := c.store.Save(ctx, stored); err != nil {
						return nil, err
					}
				}
				if _, _, err := checkin.New(c.http, c.checkinURL, retries).Do(ctx, stored.GCM.AndroidID, stored.GCM.SecurityToken); err == nil {
					c.creds = stored
					return stored, nil
				}
			}
			// refresh or check-in failed; fall through to a fresh registration
		}
	}

	return c.fullRegister(ctx)
}

func (c *Client) fullRegister(ctx context.Context) (*Credentials, error) {
	retries := c.httpRetries()

	mat, err := keys.Generate()
	if err != nil {
		return nil, err
	}

	androidID, securityToken, err := checkin.New(c.http, c.checkinURL, retries).Do(ctx, 0, 0)
	if err != nil {
		return nil, err
	}

	gcmToken, gcmAppID, err := register.Register3(ctx, c.http, c.register3URL, retries, androidID, securityToken, c.cfg.BundleID)
	if err != nil {
		return nil, err
	}

	// InstallFIS takes the Firebase appId ("1:NNN:android:..."), never the GCM
	// subtype gcmAppID ("wp:{bundle}#{uuid}"); they look interchangeable and are not.
	fis, err := register.InstallFIS(ctx, c.http, c.fisURL(), c.cfg.APIKey, c.cfg.AppID, retries)
	if err != nil {
		return nil, err
	}

	reg, err := register.RegisterFCM(ctx, c.http, c.fcmRegURL(), c.cfg.APIKey, fis.Token, gcmToken, mat.Public, mat.Secret, c.cfg.VAPIDKey, retries)
	if err != nil {
		return nil, err
	}

	creds := &Credentials{
		Keys: KeyMaterial{Public: mat.Public, Private: mat.Private, Secret: mat.Secret},
		GCM:  GCMIdentity{Token: gcmToken, AppID: gcmAppID, AndroidID: androidID, SecurityToken: securityToken},
		FCM: FCMRecord{
			Registration: reg,
			Installation: InstallationRecord{
				Token: fis.Token, RefreshToken: fis.RefreshToken, FID: fis.FID,
				ExpiresIn: fis.ExpiresIn, CreatedAt: time.Now().Unix(),
			},
		},
		Config: ConfigSnapshot{BundleID: c.cfg.BundleID, ProjectID: c.cfg.ProjectID, VAPIDKey: c.cfg.VAPIDKey},
	}

	if c.store != nil {
		if err := c.store.Save(ctx, creds); err != nil {
			return nil, err
		}
	}
	c.creds = creds
	if c.onCreds != nil {
		c.onCreds(creds)
	}
	return creds, nil
}

// Listen connects, logs in, and delivers messages until ctx is cancelled,
// reconnecting with quadratic backoff on a reset up to the retry limit.
func (c *Client) Listen(ctx context.Context) error {
	if c.creds == nil {
		if _, err := c.Register(ctx); err != nil {
			return err
		}
	}

	c.setState(StateStartingTasks)

	var lastErr error
	for try := 0; ; {
		c.setState(StateStartingConnection)
		rawConn, err := c.dial(ctx, MCSHost+":"+MCSPort)
		if err != nil {
			lastErr = err
			if done, rerr := c.afterReset(ctx, nil, &try, lastErr); done {
				return rerr
			}
			continue
		}

		conn := mcs.NewConn(rawConn)
		c.setState(StateStartingLogin)
		// One snapshot drives both the advertisement and the dedupe seed for
		// this connection, so the two cannot drift apart.
		advertised := c.loginPersistentIDs()
		lr := mcs.BuildLoginRequest(mcs.LoginConfig{
			AndroidID:     c.creds.GCM.AndroidID,
			SecurityToken: c.creds.GCM.SecurityToken,
			ChromeVersion: ChromeVersion,
			PersistentIDs: advertised,
			HeartbeatMS:   int(c.tun.ServerHeartbeat / time.Millisecond),
		})
		if err := conn.Login(lr); err != nil {
			lastErr = err
			if done, rerr := c.afterReset(ctx, conn, &try, lastErr); done {
				return rerr
			}
			continue
		}

		c.setState(StateStarted)
		try = 0
		// The server has recorded the advertised ids, so drop them: re-sending
		// the full history on every reconnect would grow the login request and
		// the stored creds without bound. Ids received from here on accumulate
		// again and are advertised on the next login.
		c.clearAdvertisedPersistentIDs(ctx, advertised)

		err = conn.Run(ctx, mcs.Handlers{OnData: c.handleData, Log: c.log}, mcs.RunParams{
			ClientHeartbeatMS:       int(c.tun.ClientHeartbeat / time.Millisecond),
			AckTimeout:              c.tun.HeartbeatAckTO,
			MonitorInterval:         c.tun.MonitorInterval,
			SelectiveAck:            c.tun.SelectiveAcks,
			AbortOnSequentialErrors: c.tun.AbortOnSeqErrors,
			SeenPersistentIDs:       advertised,
		})

		select {
		case <-ctx.Done():
			c.setState(StateStopping)
			_ = conn.Close()
			c.setState(StateStopped)
			return nil
		default:
		}

		lastErr = err
		if done, rerr := c.afterReset(ctx, conn, &try, lastErr); done {
			return rerr
		}
	}
}

// afterReset closes the connection, applies backoff, and reports whether Listen
// should give up (and with what error). It returns done=true on ctx cancellation
// (clean stop, nil error) or once the retry budget is exhausted (last error).
func (c *Client) afterReset(ctx context.Context, conn *mcs.Conn, try *int, lastErr error) (done bool, err error) {
	select {
	case <-ctx.Done():
		c.setState(StateStopping)
		if conn != nil {
			_ = conn.Close()
		}
		c.setState(StateStopped)
		return true, nil
	default:
	}

	c.setState(StateResetting)
	if conn != nil {
		_ = conn.Close()
	}

	wait := c.tun.ResetInterval
	if q := c.tun.BackoffBase * time.Duration((*try)*(*try)); q > wait {
		wait = q
	}
	select {
	case <-ctx.Done():
		c.setState(StateStopping)
		c.setState(StateStopped)
		return true, nil
	case <-time.After(wait):
	}

	*try++
	if *try > c.tun.ConnectionRetry {
		c.setState(StateStopped)
		return true, lastErr
	}
	return false, nil
}

// clearAdvertisedPersistentIDs drops the ids a successful login just advertised.
// The server has recorded them in received_persistent_id, so holding on would
// grow every future login request and the persisted creds without bound. The
// one-shot seed is dropped too, now that it has been advertised. Ids received
// after this accumulate again and are advertised on the next login.
func (c *Client) clearAdvertisedPersistentIDs(ctx context.Context, advertised []string) {
	if len(advertised) == 0 {
		return
	}
	gone := make(map[string]struct{}, len(advertised))
	for _, id := range advertised {
		gone[id] = struct{}{}
	}

	c.mu.Lock()
	c.seededPIDs = nil
	var creds *Credentials
	if c.creds != nil && len(c.creds.PersistentIDs) > 0 {
		var kept []string
		for _, id := range c.creds.PersistentIDs {
			if _, drop := gone[id]; !drop {
				kept = append(kept, id)
			}
		}
		if len(kept) != len(c.creds.PersistentIDs) {
			c.creds.PersistentIDs = kept
			creds = c.creds
		}
	}
	c.mu.Unlock()

	if creds != nil && c.store != nil {
		if err := c.store.Save(ctx, creds); err != nil {
			c.log.Warn("persist cleared persistent ids", "err", err)
		}
	}
}

// loginPersistentIDs returns the ids to advertise in received_persistent_id so
// the server skips redelivering messages we already have. It is the seeded ids
// plus everything recordPersistentID has added since the last login,
// deduplicated. creds.PersistentIDs is appended under the lock, so the read is
// locked too.
func (c *Client) loginPersistentIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.seededPIDs)+len(c.creds.PersistentIDs))
	have := make(map[string]struct{}, cap(ids))
	add := func(id string) {
		if _, ok := have[id]; ok {
			return
		}
		have[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, id := range c.seededPIDs {
		add(id)
	}
	for _, id := range c.creds.PersistentIDs {
		add(id)
	}
	return ids
}

// handleData decrypts an inbound data message and delivers it. It is the OnData
// hook the MCS read loop calls; a returned error counts as a NOTIFY failure.
func (c *Client) handleData(persistentID string, appData map[string]string, rawData []byte) error {
	mat := keys.Material{Public: c.creds.Keys.Public, Private: c.creds.Keys.Private, Secret: c.creds.Keys.Secret}
	priv, err := keys.PrivateRaw(mat)
	if err != nil {
		return err
	}
	pub, err := keys.PublicRaw(mat)
	if err != nil {
		return err
	}
	secret, err := keys.Secret(mat)
	if err != nil {
		return err
	}

	params := ece.Params{
		Encoding:   pickEncoding(appData),
		UAPrivate:  priv,
		UAPublic:   pub,
		AuthSecret: secret,
		Ciphertext: rawData,
	}
	if params.Encoding == "aesgcm" {
		as, err := dhValue(appData)
		if err != nil {
			return err
		}
		salt, err := saltValue(appData)
		if err != nil {
			return err
		}
		params.ASPublic = as
		params.Salt = salt
	}

	plain, err := ece.Decrypt(params)
	if err != nil {
		return err
	}

	data := map[string]any{}
	if err := json.Unmarshal(plain, &data); err != nil {
		data = map[string]any{"message": string(plain)}
	}

	msg := Message{
		PersistentID: persistentID,
		AppData:      appData,
		Data:         data,
		Raw:          plain,
		Context:      c.cbContext,
	}

	if err := c.deliver(msg); err != nil {
		return err
	}

	c.recordPersistentID(persistentID)
	return nil
}

func (c *Client) deliver(msg Message) error {
	if c.onMessage != nil {
		if err := callOnMessage(c.onMessage, msg); err != nil {
			return err
		}
	}
	// Buffered, drop-oldest: a slow Messages() consumer must never stall the
	// read loop, so when the buffer is full we discard the oldest message to
	// make room for the newest.
	select {
	case c.msgCh <- msg:
	default:
		select {
		case <-c.msgCh:
		default:
		}
		select {
		case c.msgCh <- msg:
		default:
		}
	}
	return nil
}

func callOnMessage(fn func(Message) error, msg Message) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("fcmrecv: message callback panicked: %v", r)
		}
	}()
	return fn(msg)
}

func (c *Client) recordPersistentID(pid string) {
	c.mu.Lock()
	if c.creds != nil {
		found := false
		for _, id := range c.creds.PersistentIDs {
			if id == pid {
				found = true
				break
			}
		}
		if !found {
			c.creds.PersistentIDs = append(c.creds.PersistentIDs, pid)
		}
	}
	creds := c.creds
	c.mu.Unlock()

	if c.store != nil && creds != nil {
		if err := c.store.Save(context.Background(), creds); err != nil {
			c.log.Warn("persist persistent id", "err", err)
		}
	}
}
