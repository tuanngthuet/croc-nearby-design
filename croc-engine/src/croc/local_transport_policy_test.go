package croc

import "testing"

func TestLocalCrocFilesStayOnTCPAndMediaUsesQUIC(t *testing.T) {
	if err := validateLocalNetworkOptions(Options{LocalNetwork: true, Transport: TransportRelay, RelayAddress: "192.168.0.2:43127"}); err != nil {
		t.Fatal(err)
	}
	if err := validateLocalNetworkOptions(Options{LocalNetwork: true, Transport: TransportQUIC}); err == nil {
		t.Fatal("file session accepted QUIC")
	}
	if err := validateLocalNetworkOptions(Options{LocalNetwork: true, MediaSession: true, Transport: TransportQUIC}); err != nil {
		t.Fatal(err)
	}
	for _, o := range []Options{
		{LocalNetwork: true, PublicRelay: true},
		{LocalNetwork: true, Transport: TransportDERP},
		{LocalNetwork: true, RelayAddress: "relay.croc.example:9009"},
		{LocalNetwork: true, RelayAddress: "8.8.8.8:9009"},
	} {
		if err := validateLocalNetworkOptions(o); err == nil {
			t.Fatalf("accepted Internet policy: %+v", o)
		}
	}
	client := &Client{Options: Options{LocalNetwork: true, Transport: TransportAuto}}
	client.tailcat.transferBytes.Store(1 << 30)
	if client.localTailcatSupported() {
		t.Fatal("offline receiver advertised an Internet transport")
	}
	client.startTailcatPreparation()
	if client.tailcat.prepareReady != nil {
		t.Fatal("offline file session started Tailcat discovery")
	}
}
