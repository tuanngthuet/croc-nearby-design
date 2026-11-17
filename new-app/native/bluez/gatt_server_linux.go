package bluez

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
	"github.com/schollz/croc/v11/src/discovery"
)

const (
	GattUUID                = discovery.BLEServiceUUID
	metadataUUID            = "c0de0011-7b4a-48f9-9c2d-8f0a4b1e0101"
	rxUUID                  = "c0de0012-7b4a-48f9-9c2d-8f0a4b1e0101"
	txUUID                  = "c0de0013-7b4a-48f9-9c2d-8f0a4b1e0101"
	serviceInterface        = daemon + ".GattService1"
	characteristicInterface = daemon + ".GattCharacteristic1"
	propertyInterface       = "org.freedesktop.DBus.Properties"
	managerInterface        = "org.freedesktop.DBus.ObjectManager"
	advertInterface         = daemon + ".LEAdvertisement1"
	gattManager             = daemon + ".GattManager1"
	advertManager           = daemon + ".LEAdvertisingManager1"
	gattRoot                = dbus.ObjectPath("/com/tuanngthuet/croc_nearby/gatt")
	servicePath             = gattRoot + "/service0"
	metadataPath            = servicePath + "/char0"
	rxPath                  = servicePath + "/char1"
	txPath                  = servicePath + "/char2"
	advertPath              = dbus.ObjectPath("/com/tuanngthuet/croc_nearby/advert")
	gattIdleTimeout         = 2 * time.Minute
)

type Metadata struct {
	Token      string `json:"token"`
	Name       string `json:"name"`
	WiFiDirect bool   `json:"p2p,omitempty"`
	FrameSize  int    `json:"gatt_frame,omitempty"`
}

type GATTServer struct {
	bus              *dbus.Conn
	owner            string
	adapter          dbus.ObjectPath
	metadata         []byte
	beacon           []byte
	name             string
	tree             deviceObjects
	incoming         chan net.Conn
	done             chan struct{}
	once             sync.Once
	mu               sync.Mutex
	active           *serverGattConn
	retired          *serverGattConn
	peers            map[dbus.ObjectPath]struct{}
	disconnectDevice func(context.Context, dbus.ObjectPath) error
	advertMu         sync.Mutex
	advertising      bool
}

var localGATTServers = struct {
	sync.Mutex
	servers map[*GATTServer]struct{}
}{servers: make(map[*GATTServer]struct{})}

// Some controllers cannot restore simultaneous advertising while opening a
// central link. Suspend only this process's beacons; keep GATT registered.
func pauseLocalGATTAdvertisements(ctx context.Context) (func(), error) {
	localGATTServers.Lock()
	servers := make([]*GATTServer, 0, len(localGATTServers.servers))
	for s := range localGATTServers.servers {
		servers = append(servers, s)
	}
	localGATTServers.Unlock()
	var paused []*GATTServer
	resume := func() {
		for _, s := range paused {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := s.setAdvertising(cleanup, true); err != nil {
				traceGATT("beacon resume failed: %v", err)
			}
			cancel()
		}
	}
	for _, s := range servers {
		if err := s.setAdvertising(ctx, false); err != nil {
			resume()
			return nil, err
		}
		paused = append(paused, s)
	}
	return resume, nil
}

func (s *GATTServer) Advertising() bool {
	s.advertMu.Lock()
	defer s.advertMu.Unlock()
	return s.advertising
}

func (s *GATTServer) setAdvertising(ctx context.Context, enabled bool) error {
	s.advertMu.Lock()
	defer s.advertMu.Unlock()
	select {
	case <-s.done:
		return nil
	default:
	}
	if s.advertising == enabled {
		return nil
	}
	radio := s.bus.Object(s.owner, s.adapter)
	var err error
	if enabled {
		err = radio.CallWithContext(ctx, advertManager+".RegisterAdvertisement", 0, advertPath, map[string]dbus.Variant{}).Err
	} else {
		err = radio.CallWithContext(ctx, advertManager+".UnregisterAdvertisement", 0, advertPath).Err
	}
	if err == nil {
		s.advertising = enabled
	}
	return err
}

type gattAddress string

func (a gattAddress) Network() string { return "bluetooth-gatt" }
func (a gattAddress) String() string  { return string(a) }

type acceptedGattConn struct {
	net.Conn
	server  *GATTServer
	session *serverGattConn
}

func (c *acceptedGattConn) LocalAddr() net.Addr  { return gattAddress("local") }
func (c *acceptedGattConn) RemoteAddr() net.Addr { return gattAddress(c.session.device) }

func (c *acceptedGattConn) Close() error {
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	_ = c.Conn.Close()
	if c.server.active == c.session {
		if c.server.retired != nil {
			c.server.retired.pipe.close()
		}
		c.server.retired = c.session
		c.server.active = nil
		// Give queued TLS close frames time to drain, then release the actual
		// incoming bearer too. Closing a net.Pipe does not disconnect BlueZ.
		time.AfterFunc(5*time.Second, func() { c.server.disconnectRetired(c.session) })
	}
	return nil
}

type objectManager struct{ tree deviceObjects }

func (m objectManager) GetManagedObjects() (deviceObjects, *dbus.Error) { return m.tree, nil }

type advertisement struct{}

func (advertisement) Release() *dbus.Error { return nil }

func (Provider) StartGATT(parent context.Context, metadata Metadata) (_ *GATTServer, resultErr error) {
	defer func() { resultErr = classifyBluetoothError(resultErr) }()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	metadata.FrameSize = gattMaxFrame
	raw, err := json.Marshal(metadata)
	if err != nil || len(raw) > 192 || len(metadata.Token) == 0 || len(metadata.Token) > 64 || len(metadata.Name) > 48 {
		return nil, errors.New("invalid Nearby BLE metadata")
	}
	beacon, err := discovery.EncodeBLEAdvertisement(metadata.Token, metadata.WiFiDirect)
	if err != nil {
		return nil, err
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			bus.Close()
		}
	}()
	all, err := objects(ctx, bus)
	if err != nil {
		return nil, err
	}
	local, err := selectAdapter(all)
	if err != nil {
		return nil, err
	}
	if all[local.path][gattManager] == nil || all[local.path][advertManager] == nil {
		return nil, errors.New("BlueZ adapter cannot advertise a GATT server")
	}
	var owner string
	if err := bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, daemon).Store(&owner); err != nil {
		return nil, err
	}
	signals, err := radioSignals(ctx, bus, owner, local.path)
	if err != nil {
		return nil, err
	}
	s := &GATTServer{
		bus: bus, owner: owner, adapter: local.path, metadata: raw, beacon: beacon, name: metadata.Name,
		tree: make(deviceObjects), incoming: make(chan net.Conn, 1), done: make(chan struct{}),
	}
	s.disconnectDevice = func(ctx context.Context, device dbus.ObjectPath) error {
		remote := bus.Object(owner, device)
		for _, key := range []string{"Paired", "Trusted"} {
			var value dbus.Variant
			if err := remote.CallWithContext(ctx, propertyInterface+".Get", 0, deviceInterface, key).Store(&value); err != nil {
				return err
			}
			if protected, _ := value.Value().(bool); protected {
				return nil
			}
		}
		return disconnectRemoteGATT(ctx, bus, device)
	}
	if err := s.export(); err != nil {
		return nil, err
	}
	radio := bus.Object(owner, local.path)
	if err := radio.CallWithContext(ctx, gattManager+".RegisterApplication", 0, gattRoot, map[string]dbus.Variant{}).Err; err != nil {
		return nil, err
	}
	if err := radio.CallWithContext(ctx, advertManager+".RegisterAdvertisement", 0, advertPath, map[string]dbus.Variant{}).Err; err != nil {
		return nil, err
	}
	s.advertising = true
	localGATTServers.Lock()
	localGATTServers.servers[s] = struct{}{}
	localGATTServers.Unlock()
	keep = true
	go watchRadio(parent, bus, signals, owner, local.path, s.done, func() { _ = s.Close() })
	return s, nil
}

func (s *GATTServer) export() error {
	if err := s.properties(servicePath, serviceInterface, map[string]any{"UUID": GattUUID, "Primary": true}); err != nil {
		return err
	}
	for _, characteristic := range []struct {
		path    dbus.ObjectPath
		uuid    string
		flags   []string
		methods any
	}{
		{metadataPath, metadataUUID, []string{"read"}, gattMetadata{s}},
		{rxPath, rxUUID, []string{"write"}, gattRX{s}},
		{txPath, txUUID, []string{"read"}, gattTX{s}},
	} {
		if err := s.properties(characteristic.path, characteristicInterface, map[string]any{
			"UUID": characteristic.uuid, "Service": servicePath, "Flags": characteristic.flags,
		}); err != nil {
			return err
		}
		if err := s.bus.Export(characteristic.methods, characteristic.path, characteristicInterface); err != nil {
			return err
		}
	}
	if err := s.bus.Export(objectManager{s.tree}, gattRoot, managerInterface); err != nil {
		return err
	}
	if err := s.properties(advertPath, advertInterface, map[string]any{
		"Type": "peripheral", "Discoverable": true, "ServiceData": map[string]dbus.Variant{GattUUID: dbus.MakeVariant(s.beacon)}, "LocalName": s.name,
	}); err != nil {
		return err
	}
	delete(s.tree, advertPath)
	return s.bus.Export(advertisement{}, advertPath, advertInterface)
}

func (s *GATTServer) properties(location dbus.ObjectPath, iface string, props map[string]any) error {
	mapped := make(map[string]*prop.Prop, len(props))
	values := make(map[string]dbus.Variant, len(props))
	for name, value := range props {
		mapped[name] = &prop.Prop{Value: value}
		values[name] = dbus.MakeVariant(value)
	}
	_, err := prop.Export(s.bus, location, prop.Map{iface: mapped})
	if err != nil {
		return err
	}
	s.tree[location] = map[string]map[string]dbus.Variant{iface: values}
	return nil
}

func gattError(name string) *dbus.Error { return dbus.NewError(daemon+".Error."+name, nil) }

type gattMetadata struct{ s *GATTServer }

func (c gattMetadata) ReadValue(sender dbus.Sender, opts map[string]dbus.Variant) ([]byte, *dbus.Error) {
	if string(sender) != c.s.owner {
		return nil, gattError("NotAuthorized")
	}
	offset, _ := opts["offset"].Value().(uint16)
	if int(offset) > len(c.s.metadata) {
		return nil, gattError("InvalidOffset")
	}
	return c.s.metadata[offset:], nil
}

type gattRX struct{ s *GATTServer }

func (c gattRX) WriteValue(sender dbus.Sender, packet []byte, opts map[string]dbus.Variant) *dbus.Error {
	if string(sender) != c.s.owner {
		return gattError("NotAuthorized")
	}
	device, _ := opts["device"].Value().(dbus.ObjectPath)
	offset, _ := opts["offset"].Value().(uint16)
	if !device.IsValid() || offset != 0 || checkGattPacket(packet) != nil {
		return gattError("InvalidArguments")
	}
	mtu, _ := opts["mtu"].Value().(uint16)
	if len(packet) > gattFrameLimit(mtu) {
		return gattError("InvalidValueLength")
	}
	return c.s.write(device, packet, mtu)
}

func (s *GATTServer) write(device dbus.ObjectPath, packet []byte, mtus ...uint16) *dbus.Error {
	var mtu uint16
	if len(mtus) > 0 {
		mtu = mtus[0]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return gattError("Failed")
	default:
	}
	if packet[0] == gattOpen {
		if s.active != nil {
			return gattError("InProgress")
		}
		if s.retired != nil {
			s.retired.pipe.close()
			s.retired = nil
		}
		conn := newServerGattConn(device, gattOpenLimit(packet, mtu))
		select {
		case s.incoming <- &acceptedGattConn{Conn: conn.pipe.stream, server: s, session: conn}:
			s.active = conn
			if s.peers == nil {
				s.peers = make(map[dbus.ObjectPath]struct{})
			}
			s.peers[device] = struct{}{}
			conn.lastActivity = time.Now()
			time.AfterFunc(gattIdleTimeout, func() { s.expire(conn) })
			return nil
		default:
			conn.pipe.close()
			return gattError("InProgress")
		}
	}
	if s.active == nil || s.active.device != device {
		return gattError("NotAuthorized")
	}
	if len(packet) > s.active.frameSize {
		return gattError("InvalidValueLength")
	}
	switch packet[0] {
	case gattData:
		if s.active.pipe.put(packet[1:]) {
			s.active.lastActivity = time.Now()
			return nil
		}
		return gattError("InProgress")
	case gattEnd:
		finished := s.active
		finished.pipe.close()
		s.active = nil
		time.AfterFunc(250*time.Millisecond, func() { s.disconnectRetired(finished) })
		return nil
	default:
		return gattError("InvalidArguments")
	}
}

type gattTX struct{ s *GATTServer }

func (c gattTX) ReadValue(sender dbus.Sender, opts map[string]dbus.Variant) ([]byte, *dbus.Error) {
	if string(sender) != c.s.owner {
		return nil, gattError("NotAuthorized")
	}
	offset, _ := opts["offset"].Value().(uint16)
	if offset != 0 {
		return nil, gattError("InvalidOffset")
	}
	device, _ := opts["device"].Value().(dbus.ObjectPath)
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	active := c.s.active
	if active == nil || active.device != device {
		active = c.s.retired
	}
	if active == nil || active.device != device {
		return nil, gattError("NotAuthorized")
	}
	packet := active.pull()
	// The client continues polling while the engine transfers on another
	// transport. A successful read keeps that control connection alive.
	active.lastActivity = time.Now()
	if packet[0] == gattEnd {
		active.pipe.close()
		if c.s.active == active {
			c.s.active = nil
		}
		if c.s.retired == active {
			c.s.retired = nil
		}
		time.AfterFunc(250*time.Millisecond, func() { c.s.disconnectRetired(active) })
	}
	return packet, nil
}

// Disconnect only an endpoint that opened this server's Croc control stream.
// Keep the generation check and disconnect serialized with a new GATT open.
func (s *GATTServer) disconnectRetired(which *serverGattConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.disconnectDevice == nil {
		return
	}
	if s.active != nil && s.active.device == which.device {
		return
	}
	if s.retired != nil && s.retired.device == which.device && s.retired != which {
		return
	}
	if _, owned := s.peers[which.device]; !owned {
		return
	}
	if s.retired == which {
		which.pipe.close()
		s.retired = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.disconnectDevice(ctx, which.device); err == nil {
		delete(s.peers, which.device)
		traceGATT("incoming bearer cleanup completed: %s", which.device)
	} else {
		traceGATT("incoming bearer cleanup: %v", err)
	}
}

func (s *GATTServer) expire(which *serverGattConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == which || s.retired == which {
		if remaining := gattIdleTimeout - time.Since(which.lastActivity); remaining > 0 {
			time.AfterFunc(remaining, func() { s.expire(which) })
		} else {
			which.pipe.close()
			if s.active == which {
				s.active = nil
			}
			if s.retired == which {
				s.retired = nil
			}
		}
	}
}

func (s *GATTServer) Accept() (net.Conn, error) {
	for {
		select {
		case <-s.done:
			return nil, net.ErrClosed
		case client := <-s.incoming:
			s.mu.Lock()
			closed := s.active != client.(*acceptedGattConn).session
			select {
			case <-s.done:
				closed = true
			default:
			}
			s.mu.Unlock()
			if closed {
				client.Close()
				continue
			}
			return client, nil
		}
	}
}
func (s *GATTServer) Addr() net.Addr        { return gattAddress(GattUUID) }
func (s *GATTServer) Done() <-chan struct{} { return s.done }
func (s *GATTServer) Close() error {
	s.once.Do(func() {
		localGATTServers.Lock()
		delete(localGATTServers.servers, s)
		localGATTServers.Unlock()
		s.mu.Lock()
		close(s.done)
		if s.active != nil {
			s.active.pipe.close()
			s.active = nil
		}
		if s.retired != nil {
			s.retired.pipe.close()
			s.retired = nil
		}
		devices := make([]dbus.ObjectPath, 0, len(s.peers))
		for device := range s.peers {
			devices = append(devices, device)
		}
		clear(s.peers)
		s.mu.Unlock()
		if s.disconnectDevice != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			for _, device := range devices {
				_ = s.disconnectDevice(cleanup, device)
			}
			cancel()
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		s.advertMu.Lock()
		defer s.advertMu.Unlock()
		s.advertising = false
		radio := s.bus.Object(s.owner, s.adapter)
		_ = radio.CallWithContext(ctx, advertManager+".UnregisterAdvertisement", 0, advertPath).Err
		_ = radio.CallWithContext(ctx, gattManager+".UnregisterApplication", 0, gattRoot).Err
		_ = s.bus.Close()
	})
	return nil
}
