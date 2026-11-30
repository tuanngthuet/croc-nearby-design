package fcmrecv

const (
	GCMServerKey    = "BDOU99-h67HcA6JeFXHbSNMu7e2yNNu3RzoMj8TM4W88jITfq7ZmPvIM1Iv-4_l2LxQcYwhqby2xGpWwzjfAnG4"
	ChromeVersion   = "94.0.4606.51"
	SDKVersion      = "w:0.6.6"
	AuthVersion     = "FIS_v2"
	GCMRegisterApp  = "org.chromium.linux"
	DefaultBundleID = "receiver.push.com"

	MCSHost    = "mtalk.google.com"
	MCSPort    = "5228"
	MCSVersion = 41 // raw byte; server also accepts legacy 38

	HostCheckin   = "https://android.clients.google.com/checkin"
	HostRegister3 = "https://android.clients.google.com/c2dm/register3"
	HostFIS       = "https://firebaseinstallations.googleapis.com/v1/projects/%s/installations"
	HostFCMReg    = "https://fcmregistrations.googleapis.com/v1/projects/%s/registrations"
)

// MCS stanza tags (ordinal, not proto field numbers)
const (
	TagHeartbeatPing     = 0
	TagHeartbeatAck      = 1
	TagLoginRequest      = 2
	TagLoginResponse     = 3
	TagClose             = 4
	TagIqStanza          = 7
	TagDataMessageStanza = 8
	TagStreamErrorStanza = 10
)

const (
	SelectiveAckExtensionID = 12
	StreamAckExtensionID    = 13
)
