package croc

import "github.com/schollz/peerdiscovery"

// DiscoverLocalPeers exposes the same UDP multicast discovery used by Croc's
// local sender/receiver. Callers may supply device-list metadata via PayloadFunc
// and observe presence via Notify; this does not authenticate discovered peers.
func DiscoverLocalPeers(settings ...peerdiscovery.Settings) ([]peerdiscovery.Discovered, error) {
	return peerdiscovery.Discover(settings...)
}
