// Package discovery owns nearby presence: multicast sockets and memberships,
// announcement encoding/validation, rate limiting, peer expiration, and merging
// LAN and BLE observations. Presence metadata is untrusted; device connections
// still authenticate using Croc PAKE.
//
// Linux uses OS interface enumeration by default. Restricted platforms can set
// an InterfaceProvider before Start; Android supplies snapshots from public
// platform APIs and holds a Wi-Fi multicast receive lock. Network changes are
// reconciled without restarting discovery or the shared device connection.
// No discovery socket carries file payloads or screen frames: files use Croc
// TCP and streaming uses Croc QUIC DATAGRAM.
package discovery
