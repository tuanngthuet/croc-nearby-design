package bluez

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/schollz/croc/v11/src/discovery"

	"github.com/godbus/dbus/v5"
)

type Observation struct {
	Metadata Metadata
	Endpoint string
}

type Scanner struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (Provider) StartScan(parent context.Context, observe func(Observation), busy func() bool) (_ *Scanner, resultErr error) {
	defer func() { resultErr = classifyBluetoothError(resultErr) }()
	ctx, cancel := context.WithCancel(parent)
	limit, done := context.WithTimeout(ctx, 4*time.Second)
	defer done()
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		cancel()
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			cancel()
			bus.Close()
		}
	}()
	all, err := objects(limit, bus)
	if err != nil {
		return nil, err
	}
	local, err := selectAdapter(all)
	if err != nil {
		return nil, err
	}
	var owner string
	if err := bus.BusObject().CallWithContext(limit, "org.freedesktop.DBus.GetNameOwner", 0, daemon).Store(&owner); err != nil {
		return nil, err
	}
	signals, err := radioSignals(limit, bus, owner, local.path)
	if err != nil {
		return nil, err
	}
	// Subscribe before scanning so the first received advertisement is not lost.
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(owner), dbus.WithMatchInterface(propertyInterface), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchArg(0, deviceInterface), dbus.WithMatchPathNamespace(local.path)},
		{dbus.WithMatchSender(owner), dbus.WithMatchInterface(managerInterface), dbus.WithMatchMember("InterfacesAdded")},
		{dbus.WithMatchSender(owner), dbus.WithMatchInterface(managerInterface), dbus.WithMatchMember("InterfacesRemoved")},
	} {
		if err := bus.AddMatchSignalContext(limit, match...); err != nil {
			return nil, err
		}
	}
	updates := make(chan *dbus.Signal, 256)
	bus.Signal(updates)
	radio := bus.Object(owner, local.path)
	if err := radio.CallWithContext(limit, adapterInterface+".SetDiscoveryFilter", 0,
		map[string]dbus.Variant{
			"Transport":     dbus.MakeVariant("le"),
			"DuplicateData": dbus.MakeVariant(true),
		}).Err; err != nil {
		return nil, err
	}
	if err := radio.CallWithContext(limit, adapterInterface+".StartDiscovery", 0).Err; err != nil {
		return nil, err
	}
	started = true
	scanner := &Scanner{cancel: cancel, done: make(chan struct{})}
	go watchRadio(ctx, bus, signals, owner, local.path, scanner.done, cancel)
	go func() {
		defer close(scanner.done)
		defer bus.Close()
		defer func() {
			closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = radio.CallWithContext(closeCtx, adapterInterface+".StopDiscovery", 0).Err
		}()
		scanNearby(ctx, bus, owner, local.path, updates, all, observe, busy)
	}()
	return scanner, nil
}

func (s *Scanner) Close() error {
	s.cancel()
	<-s.done
	return nil
}

func (s *Scanner) Done() <-chan struct{} { return s.done }

// beaconObserver only renews a candidate on an actual advertising/RSSI event.
// Reading BlueZ's cached objects on a timer would keep departed devices alive.
type beaconObserver struct {
	owner   string
	adapter dbus.ObjectPath
	peers   map[dbus.ObjectPath]*beaconRecord
}
type beaconRecord struct {
	props              map[string]dbus.Variant
	reported, received time.Time
}

func newBeaconObserver(owner string, adapter dbus.ObjectPath, initial deviceObjects) *beaconObserver {
	b := &beaconObserver{owner: owner, adapter: adapter, peers: make(map[dbus.ObjectPath]*beaconRecord)}
	for path, interfaces := range initial {
		props := interfaces[deviceInterface]
		if _, ok := metadataFromAdvertisement(props); ok && strings.HasPrefix(string(path), string(adapter)+"/dev_") {
			b.peers[path] = &beaconRecord{props: props, received: time.Now()}
		}
	}
	return b
}
func metadataFromAdvertisement(props map[string]dbus.Variant) (Metadata, bool) {
	serviceData, _ := props["ServiceData"].Value().(map[string]dbus.Variant)
	data, _ := serviceData[GattUUID].Value().([]byte)
	token, direct, err := discovery.DecodeBLEAdvertisement(data)
	if err != nil {
		return Metadata{}, false
	}
	name, _ := props["Name"].Value().(string)
	if !utf8.ValidString(name) {
		name = ""
	}
	return Metadata{Token: token, Name: name, WiFiDirect: direct}, true
}
func (b *beaconObserver) signal(signal *dbus.Signal, now time.Time) (Observation, bool) {
	if signal == nil || signal.Sender != b.owner {
		return Observation{}, false
	}
	path := signal.Path
	var changed map[string]dbus.Variant
	switch signal.Name {
	case propertyInterface + ".PropertiesChanged":
		if len(signal.Body) < 2 || signal.Body[0] != deviceInterface {
			return Observation{}, false
		}
		changed, _ = signal.Body[1].(map[string]dbus.Variant)
		if len(signal.Body) >= 3 {
			invalid, _ := signal.Body[2].([]string)
			for _, key := range invalid {
				if key == "ServiceData" {
					delete(b.peers, path)
					return Observation{}, false
				}
			}
		}
	case managerInterface + ".InterfacesAdded":
		if len(signal.Body) != 2 {
			return Observation{}, false
		}
		path, _ = signal.Body[0].(dbus.ObjectPath)
		interfaces, _ := signal.Body[1].(map[string]map[string]dbus.Variant)
		changed = interfaces[deviceInterface]
	case managerInterface + ".InterfacesRemoved":
		if len(signal.Body) == 2 {
			path, _ = signal.Body[0].(dbus.ObjectPath)
			delete(b.peers, path)
		}
		return Observation{}, false
	default:
		return Observation{}, false
	}
	if !strings.HasPrefix(string(path), string(b.adapter)+"/dev_") {
		return Observation{}, false
	}
	record := b.peers[path]
	if record == nil {
		if _, ok := metadataFromAdvertisement(changed); !ok {
			return Observation{}, false
		}
		if len(b.peers) >= 256 {
			return Observation{}, false
		}
		record = &beaconRecord{props: make(map[string]dbus.Variant)}
		b.peers[path] = record
	}
	for key, value := range changed {
		record.props[key] = value
	}
	metadata, valid := metadataFromAdvertisement(record.props)
	if !valid {
		delete(b.peers, path)
		return Observation{}, false
	}
	_, hasData := changed["ServiceData"]
	_, hasRSSI := changed["RSSI"]
	if !hasData && !hasRSSI {
		return Observation{}, false
	}
	record.received = now
	if !record.reported.IsZero() && now.Sub(record.reported) < time.Second {
		return Observation{}, false
	}
	record.reported = now
	return Observation{Metadata: metadata, Endpoint: string(path)}, true
}
func (b *beaconObserver) expire(now time.Time) {
	for path, record := range b.peers {
		if now.Sub(record.received) > 30*time.Second {
			delete(b.peers, path)
		}
	}
}
func scanNearby(ctx context.Context, bus *dbus.Conn, owner string, adapter dbus.ObjectPath, updates <-chan *dbus.Signal, initial deviceObjects, observe func(Observation), busy func() bool) {
	beacons := newBeaconObserver(owner, adapter, initial)
	scanning := true
	nextWindow := time.Now().Add(4 * time.Second)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case signal, open := <-updates:
			if !open {
				return
			}
			if busy == nil || !busy() {
				if peer, ok := beacons.signal(signal, time.Now()); ok {
					observe(peer)
				}
			}
		case now := <-ticker.C:
			beacons.expire(now)
			idle := busy == nil || !busy()
			// Some Linux controllers suppress identical advertising reports even
			// with BlueZ DuplicateData enabled. Start a fresh four-second scan
			// window so presence is renewed by radio packets, never cached objects.
			if scanning && idle && !now.Before(nextWindow) {
				limit, cancel := context.WithTimeout(ctx, 2*time.Second)
				if bus.Object(owner, adapter).CallWithContext(limit, adapterInterface+".StopDiscovery", 0).Err == nil {
					scanning = false
				}
				cancel()
				continue
			}
			if idle != scanning {
				limit, cancel := context.WithTimeout(ctx, 2*time.Second)
				method := "StopDiscovery"
				if idle {
					method = "StartDiscovery"
				}
				err := bus.Object(daemon, adapter).CallWithContext(limit, adapterInterface+"."+method, 0).Err
				cancel()
				if err == nil {
					scanning = idle
					nextWindow = now.Add(4 * time.Second)
				}
			}
		}
	}
}
