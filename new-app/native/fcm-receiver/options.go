package fcmrecv

import (
	"log/slog"
	"net/http"
	"time"
)

func WithLogger(l *slog.Logger) Option             { return func(c *Client) { c.log = l } }
func WithCredentialStore(s CredentialStore) Option { return func(c *Client) { c.store = s } }
func WithSelectiveAcks(b bool) Option              { return func(c *Client) { c.tun.SelectiveAcks = b } }
func WithHeartbeat(server, client time.Duration) Option {
	return func(c *Client) { c.tun.ServerHeartbeat = server; c.tun.ClientHeartbeat = client }
}
func WithAckTimeout(d time.Duration) Option    { return func(c *Client) { c.tun.HeartbeatAckTO = d } }
func WithConnectionRetry(n int) Option         { return func(c *Client) { c.tun.ConnectionRetry = n } }
func WithBackoffBase(d time.Duration) Option   { return func(c *Client) { c.tun.BackoffBase = d } }
func WithResetInterval(d time.Duration) Option { return func(c *Client) { c.tun.ResetInterval = d } }
func WithMonitorInterval(d time.Duration) Option {
	return func(c *Client) { c.tun.MonitorInterval = d }
}
func WithAbortOnSequentialErrors(n int) Option { return func(c *Client) { c.tun.AbortOnSeqErrors = n } }
func WithLogWarnLimit(n int) Option            { return func(c *Client) { c.tun.LogWarnLimit = n } }
func WithVerboseDebug(b bool) Option           { return func(c *Client) { c.tun.VerboseDebug = b } }
func WithHTTPTimeout(d time.Duration) Option   { return func(c *Client) { c.tun.HTTPTimeout = d } }
func WithSeededPersistentIDs(ids []string) Option {
	return func(c *Client) { c.seededPIDs = append([]string(nil), ids...) }
}
func WithCallbackContext(v any) Option                  { return func(c *Client) { c.cbContext = v } }
func OnMessage(fn func(Message) error) Option           { return func(c *Client) { c.onMessage = fn } }
func OnCredentialsUpdated(fn func(*Credentials)) Option { return func(c *Client) { c.onCreds = fn } }

// withEndpoints overrides the four registration URLs for tests. checkin and
// register3 are plain URLs; fisFmt and fcmRegFmt keep the "%s" project-id slot
// the Host* constants use, so they are formatted the same way at call time.
// An optional http client routes requests at httptest servers without TLS.
func withEndpoints(checkin, register3, fisFmt, fcmRegFmt string, h *http.Client) Option {
	return func(c *Client) {
		c.checkinURL = checkin
		c.register3URL = register3
		c.fisFmt = fisFmt
		c.fcmRegFmt = fcmRegFmt
		if h != nil {
			c.http = h
			c.httpInjected = true
		}
	}
}
