package croc

import (
	"errors"
	"net"
)

// LocalNetwork is an engine policy, not a UI preference. Reject an Internet
// rendezvous before any Croc client goroutine, DNS lookup or dial can run.
func validateLocalNetworkOptions(o Options) error {
	if o.Transport == TransportQUIC && !o.MediaSession {
		return errors.New("QUIC is for Croc streaming; files use TCP")
	}
	if !o.LocalNetwork {
		return nil
	}
	if o.Transport == TransportDERP {
		return errors.New("Internet transport is disabled for this Croc session")
	}
	if o.PublicRelay {
		return errors.New("Internet relay is disabled for this Croc session")
	}
	for _, address := range []string{o.RelayAddress, o.RelayAddress6, o.IP} {
		if address == "" {
			continue
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return errors.New("local Croc endpoint must be an IP and port")
		}
		ip := net.ParseIP(host)
		if ip == nil || !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
			return errors.New("Internet endpoint is disabled for this Croc session")
		}
	}
	return nil
}

func (c *Client) localQUIC() bool { return c.Options.MediaSession && c.Options.LocalNetwork }
