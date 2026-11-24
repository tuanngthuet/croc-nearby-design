package fcmrecv

import (
	"errors"
	"time"
)

type Config struct {
	APIKey            string
	ProjectID         string
	AppID             string
	MessagingSenderID string // stored for completeness; never sent on the wire
	BundleID          string // optional; default "receiver.push.com"
	VAPIDKey          string // optional; default = GCMServerKey
}

type Tunables struct {
	ServerHeartbeat  time.Duration
	ClientHeartbeat  time.Duration
	HeartbeatAckTO   time.Duration
	SelectiveAcks    bool
	ConnectionRetry  int
	BackoffBase      time.Duration
	ResetInterval    time.Duration
	MonitorInterval  time.Duration
	AbortOnSeqErrors int
	LogWarnLimit     int
	VerboseDebug     bool
	HTTPTimeout      time.Duration
}

func defaultTunables() Tunables {
	return Tunables{
		ServerHeartbeat: 10 * time.Second, ClientHeartbeat: 20 * time.Second,
		HeartbeatAckTO: 5 * time.Second, SelectiveAcks: true, ConnectionRetry: 5,
		BackoffBase: 3 * time.Second, ResetInterval: 3 * time.Second,
		MonitorInterval: time.Second, AbortOnSeqErrors: 3, LogWarnLimit: 5,
		HTTPTimeout: 10 * time.Second,
	}
}

func (c *Config) applyDefaults() {
	if c.BundleID == "" {
		c.BundleID = DefaultBundleID
	}
	if c.VAPIDKey == "" {
		c.VAPIDKey = GCMServerKey
	}
}

func (c Config) validate() error {
	if c.APIKey == "" || c.ProjectID == "" || c.AppID == "" {
		return errors.New("fcmrecv: APIKey, ProjectID and AppID are required")
	}
	return nil
}
