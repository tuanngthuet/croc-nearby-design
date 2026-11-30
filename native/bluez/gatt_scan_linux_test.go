package bluez

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/schollz/croc/v11/src/discovery"
)

func beaconProperties(t *testing.T) map[string]dbus.Variant {
	t.Helper()
	data, err := discovery.EncodeBLEAdvertisement("0011223344556677", true)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]dbus.Variant{"Name": dbus.MakeVariant("Điện thoại Tuấn"),
		"ServiceData": dbus.MakeVariant(map[string]dbus.Variant{GattUUID: dbus.MakeVariant(data)})}
}

func TestBeaconDiscoveryRenewsOnlyActualRadioObservations(t *testing.T) {
	const owner = ":1.20"
	adapter, phone := dbus.ObjectPath("/org/bluez/hci0"), dbus.ObjectPath("/org/bluez/hci0/dev_phone")
	b := newBeaconObserver(owner, adapter, deviceObjects{phone: {deviceInterface: beaconProperties(t)}})
	now := time.Now()
	property := func(changed map[string]dbus.Variant) *dbus.Signal {
		return &dbus.Signal{Sender: owner, Path: phone, Name: propertyInterface + ".PropertiesChanged", Body: []any{deviceInterface, changed, []string{}}}
	}
	// A cached device remaining connected is not proof that it still advertises.
	if _, ok := b.signal(property(map[string]dbus.Variant{"Connected": dbus.MakeVariant(true)}), now); ok {
		t.Fatal("renewed cached peer without a radio observation")
	}
	for second := 0; second < 25; second++ {
		peer, ok := b.signal(property(map[string]dbus.Variant{"RSSI": dbus.MakeVariant(int16(-50))}), now.Add(time.Duration(second)*time.Second))
		if !ok || peer.Metadata.Token != "0011223344556677" || peer.Metadata.Name != "Điện thoại Tuấn" || !peer.Metadata.WiFiDirect {
			t.Fatalf("fresh advertisement was not decoded immediately at %ds: %+v", second, peer)
		}
	}
	if _, ok := b.signal(property(map[string]dbus.Variant{"Connected": dbus.MakeVariant(false)}), now.Add(26*time.Second)); ok {
		t.Fatal("disconnect renewed a departed peer")
	}
	b.expire(now.Add(time.Minute))
	if len(b.peers) != 0 {
		t.Fatal("departed device retained in the observation cache")
	}
}

func TestBeaconDiscoveryDoesNotTrustOtherAdaptersOrMalformedFrames(t *testing.T) {
	adapter, phone := dbus.ObjectPath("/org/bluez/hci0"), dbus.ObjectPath("/org/bluez/hci0/dev_phone")
	b := newBeaconObserver(":1.20", adapter, nil)
	base := dbus.Signal{Sender: ":1.20", Path: "/", Name: managerInterface + ".InterfacesAdded", Body: []any{phone, map[string]map[string]dbus.Variant{deviceInterface: beaconProperties(t)}}}
	foreign := base
	foreign.Sender = ":1.99"
	if _, ok := b.signal(&foreign, time.Now()); ok {
		t.Fatal("accepted a foreign D-Bus sender")
	}
	other := base
	other.Body = []any{dbus.ObjectPath("/org/bluez/hci1/dev_phone"), map[string]map[string]dbus.Variant{deviceInterface: beaconProperties(t)}}
	if _, ok := b.signal(&other, time.Now()); ok {
		t.Fatal("accepted a different adapter")
	}
	if _, ok := b.signal(&base, time.Now()); !ok {
		t.Fatal("did not observe InterfacesAdded beacon")
	}
	bad := &dbus.Signal{Sender: ":1.20", Path: phone, Name: propertyInterface + ".PropertiesChanged", Body: []any{deviceInterface, map[string]dbus.Variant{"ServiceData": dbus.MakeVariant(map[string]dbus.Variant{GattUUID: dbus.MakeVariant([]byte{2, 1})})}}}
	if _, ok := b.signal(bad, time.Now().Add(time.Second)); ok || len(b.peers) != 0 {
		t.Fatal("malformed update retained a previous token")
	}
}

// Explicit hardware check: advertising observations must stay fresh without
// ever connecting to the phone's GATT server.
func TestBlueZBeaconDiscoveryWithoutGATT(t *testing.T) {
	if os.Getenv("CROC_TEST_BLUEZ") != "1" {
		t.Skip("requires a nearby Croc Android release")
	}
	name := os.Getenv("CROC_TEST_BLE_NAME")
	if name == "" {
		t.Fatal("set CROC_TEST_BLE_NAME")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	observations := make(chan Observation, 64)
	scanner, err := (Provider{}).StartScan(ctx, func(p Observation) {
		if p.Metadata.Name == name {
			select {
			case observations <- p:
			default:
			}
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer scanner.Close()
	start, last, count := time.Now(), time.Time{}, 0
	for {
		select {
		case p := <-observations:
			now := time.Now()
			if !last.IsZero() && now.Sub(last) > discovery.BLEPeerExpiryTimeout {
				t.Errorf("peer disappeared for %s", now.Sub(last))
			}
			last = now
			count++
			t.Logf("beacon at %.1fs token=%s name=%q p2p=%v", now.Sub(start).Seconds(), p.Metadata.Token, p.Metadata.Name, p.Metadata.WiFiDirect)
		case <-ctx.Done():
			if count < 5 || time.Since(last) > discovery.BLEPeerExpiryTimeout {
				t.Fatalf("insufficient fresh advertisements: count=%d last_age=%s", count, time.Since(last))
			}
			return
		}
	}
}
