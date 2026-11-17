package bluez

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

type remoteGATT struct {
	op        sync.Mutex // ATT permits one outstanding request on this bearer.
	bus       *dbus.Conn
	device    dbus.ObjectPath
	ownedLink bool
	mtu       uint16
	metadata  dbus.ObjectPath
	rx, tx    dbus.ObjectPath
}

type gattSetupFailure struct {
	cause error
	token string
}

func (e *gattSetupFailure) Error() string { return e.cause.Error() }
func (e *gattSetupFailure) Unwrap() error { return e.cause }

// Keep the discovery probe from disconnecting a link while a transfer opens
// it. Control sessions take precedence once the engine marks itself busy.
var gattAccess = make(chan struct{}, 1)

func acquireGatt(ctx context.Context) error {
	select {
	case gattAccess <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func releaseGatt() { <-gattAccess }

func traceGATT(format string, args ...any) {
	if os.Getenv("CROC_DEBUG_GATT") == "1" {
		log.Printf("Croc GATT: "+format, args...)
	}
}

func openRemoteGATT(ctx context.Context, endpoint string) (_ *remoteGATT, result error) {
	limit, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	device := dbus.ObjectPath(endpoint)
	if !device.IsValid() {
		return nil, errors.New("invalid Nearby BLE device")
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	g := &remoteGATT{bus: bus, device: device}
	defer func() {
		if result != nil {
			g.close()
		}
	}()
	all, err := objects(limit, bus)
	if err != nil {
		return nil, err
	}
	props := all[device][deviceInterface]
	if props == nil {
		return nil, ErrPeerExpired
	}
	uuids, _ := props["UUIDs"].Value().([]string)
	metadata, hasBeacon := metadataFromAdvertisement(props)
	defer func() {
		if result != nil && hasBeacon {
			result = &gattSetupFailure{cause: result, token: metadata.Token}
		}
	}()
	if !includesUUID(uuids) && !hasBeacon {
		return nil, ErrPeerExpired
	}
	// Discovery has already provided this address. Do not hold a discovery
	// lease through Connect: BlueZ resumes continuous scanning immediately
	// after the first connection event, before GATT setup has completed.
	connected, _ := props["Connected"].Value().(bool)
	paired, _ := props["Paired"].Value().(bool)
	trusted, _ := props["Trusted"].Value().(bool)
	traceGATT("open %s connected=%v resolved=%v paired=%v trusted=%v beacon=%v", device, connected, props["ServicesResolved"].Value(), paired, trusted, hasBeacon)
	if connected && hasBeacon && !paired && !trusted {
		// A previous incoming connection can leave this unpaired Croc endpoint
		// connected without resolving its remote services. Reusing that bearer
		// skips Connect and can wait forever for ServicesResolved after a role
		// reversal. Discovery never opens links; establish a fresh owned control
		// bearer here. Paired/trusted devices are not forcibly disconnected.
		if err := disconnectRemoteGATT(limit, bus, device); err != nil {
			return nil, err
		}
		connected = false
		traceGATT("old bearer disconnected")
	}
	if !connected {
		remote := bus.Object(daemon, device)
		// A D-Bus context timeout does not cancel BlueZ's pending Connect.
		// Own the request before sending it so failure cleanup disconnects it.
		g.ownedLink = true
		traceGATT("requesting Connect")
		if err := remote.CallWithContext(limit, deviceInterface+".Connect", 0).Err; err != nil {
			traceGATT("Connect result: %v", err)
			if isDBusError(err, "org.bluez.Error.AlreadyConnected") || isDBusError(err, "org.bluez.Error.InProgress") {
				g.ownedLink = false // Another client owns that connection request.
			} else {
				// BlueZ can briefly report Connected before aborting this LE
				// attempt. Deferred owned-link cleanup waits for Connected=false
				// before retryGATTSetup can issue another Connect (as in Bleak).
				if isDBusError(err, "org.bluez.Error.Failed") && err.Error() == "le-connection-abort-by-local" {
					return nil, fmt.Errorf("%w: %v", unix.ECONNABORTED, err)
				}
				return nil, err
			}
		}
	}
	traceGATT("waiting for resolved services")
	for {
		all, err := objects(limit, bus)
		if err != nil {
			return nil, err
		}
		resolved, _ := all[device][deviceInterface]["ServicesResolved"].Value().(bool)
		if resolved {
			traceGATT("services resolved")
			if g.findCharacteristics(all) {
				return g, nil
			}
			return nil, errors.New("Nearby GATT characteristics are missing")
		}
		if err := sleepGatt(limit, 100*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

func (g *remoteGATT) findCharacteristics(all deviceObjects) bool {
	for host, interfaces := range all {
		service := interfaces[serviceInterface]
		uuid, _ := service["UUID"].Value().(string)
		device, _ := service["Device"].Value().(dbus.ObjectPath)
		if device != g.device || uuid != GattUUID {
			continue
		}
		for name, interfaces := range all {
			props := interfaces[characteristicInterface]
			parent, _ := props["Service"].Value().(dbus.ObjectPath)
			uuid, _ := props["UUID"].Value().(string)
			if parent != host {
				continue
			}
			switch uuid {
			case metadataUUID:
				g.metadata = name
			case rxUUID:
				g.rx = name
				g.mtu, _ = props["MTU"].Value().(uint16)
			case txUUID:
				g.tx = name
			}
		}
	}
	return g.metadata != "" && g.rx != "" && g.tx != ""
}

func (g *remoteGATT) close() {
	defer g.bus.Close()
	if g.ownedLink {
		// BlueZ 5.64 may defer the physical disconnect for two seconds.
		// Timing out after one second leaves a pending disconnect which can
		// tear down the next control handshake after the GATT gate is released.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := disconnectRemoteGATT(ctx, g.bus, g.device); err != nil {
			traceGATT("owned bearer cleanup incomplete for %s: %v", g.device, err)
		}
	}
}

func disconnectRemoteGATT(ctx context.Context, bus *dbus.Conn, device dbus.ObjectPath) error {
	remote := bus.Object(daemon, device)
	if err := remote.CallWithContext(ctx, deviceInterface+".Disconnect", 0).Err; err != nil && !isDBusError(err, "org.bluez.Error.NotConnected") {
		return err
	}
	for {
		var state dbus.Variant
		err := remote.CallWithContext(ctx, propertyInterface+".Get", 0, deviceInterface, "Connected").Store(&state)
		if isDBusError(err, "org.freedesktop.DBus.Error.UnknownObject") {
			return nil // The OS removed the disconnected device.
		}
		if err != nil {
			return err
		}
		connected, ok := state.Value().(bool)
		if !ok {
			return errors.New("invalid BlueZ connection state")
		}
		if !connected {
			return nil
		}
		if err := sleepGatt(ctx, 25*time.Millisecond); err != nil {
			return err
		}
	}
}

func (g *remoteGATT) read(ctx context.Context, path dbus.ObjectPath) ([]byte, error) {
	g.op.Lock()
	defer g.op.Unlock()
	limit, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		var value []byte
		err := g.bus.Object(daemon, path).CallWithContext(limit,
			characteristicInterface+".ReadValue", 0, map[string]dbus.Variant{}).Store(&value)
		if !isDBusError(err, "org.bluez.Error.InProgress") {
			return value, err
		}
		if err := sleepGatt(limit, 12*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

func (g *remoteGATT) write(ctx context.Context, packet []byte) error {
	g.op.Lock()
	defer g.op.Unlock()
	limit, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	options := map[string]dbus.Variant{"type": dbus.MakeVariant("request")}
	for {
		err := g.bus.Object(daemon, g.rx).CallWithContext(limit,
			characteristicInterface+".WriteValue", 0, packet, options).Err
		if !isDBusError(err, "org.bluez.Error.InProgress") {
			return err
		}
		if err := sleepGatt(limit, 12*time.Millisecond); err != nil {
			return err
		}
	}
}

// Retry setup only, before the Croc open opcode or TLS bytes are sent.
// The failed attempt has already closed its owned/pending bearer.
func retryGATTSetup(ctx context.Context, open func(context.Context) (*remoteGATT, error)) (*remoteGATT, error) {
	for attempt := 0; ; attempt++ {
		link, err := open(ctx)
		if err == nil {
			return link, nil
		}
		var network net.Error
		timeout := errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout()
		if attempt >= 1 || ctx.Err() != nil || !(timeout || errors.Is(err, unix.ECONNABORTED)) {
			return nil, err
		}
		traceGATT("setup interrupted (%v); retrying once after owned link cleanup", err)
		if err := sleepGatt(ctx, time.Second); err != nil {
			return nil, err
		}
	}
}

func (Provider) DialGATT(parent context.Context, endpoint string) (_ net.Conn, resultErr error) {
	defer func() { resultErr = classifyBluetoothError(resultErr) }()
	if err := acquireGatt(parent); err != nil {
		return nil, err
	}
	setup, done := context.WithTimeout(parent, 3*time.Second)
	resume, err := pauseLocalGATTAdvertisements(setup)
	done()
	if err != nil {
		releaseGatt()
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			resume()
		}
	}()
	var previous *gattSetupFailure
	gatt, err := retryGATTSetup(parent, func(ctx context.Context) (*remoteGATT, error) {
		if previous != nil {
			// An unpaired Android may use a new private address after an aborted
			// connection. Reobserve the SAME discovery token, never choose by name
			// or a cached MAC. Keep scanning until the replacement bearer opens.
			fresh, stop, err := rediscoverGATT(ctx, previous.token)
			if err != nil {
				return nil, err
			}
			stop()
			endpoint = fresh
		}
		link, err := openRemoteGATT(ctx, endpoint)
		if err != nil {
			errors.As(err, &previous)
		}
		return link, err
	})
	if err != nil {
		releaseGatt()
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	// Metadata explicitly opts into extended OPEN; legacy peers keep 20-byte frames.
	frameSize := gattPayload + 1
	open := []byte{gattOpen}
	metadata, readErr := gatt.read(ctx, gatt.metadata)
	if readErr == nil {
		var peer Metadata
		if json.Unmarshal(metadata, &peer) == nil && peer.FrameSize >= gattPayload+1 {
			frameSize = min(gattFrameLimit(gatt.mtu), peer.FrameSize)
			open = gattOpenFrame(frameSize)
		}
	}
	traceGATT("control framing ATT_MTU=%d frame=%d", gatt.mtu, frameSize)
	if err := gatt.write(ctx, open); err != nil {
		cancel()
		gatt.close()
		releaseGatt()
		return nil, err
	}
	wrapped := &clientGattConn{
		pipe: newGattPipe(),
		close: func() {
			traceGATT("closing control bearer %s owned=%v (parent=%v)", gatt.device, gatt.ownedLink, parent.Err())
			cancel()
			cleanup, done := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer done()
			_ = gatt.write(cleanup, []byte{gattEnd})
			gatt.close()
			resume()
			releaseGatt()
		},
	}
	go func() {
		defer wrapped.Close()
		for {
			packet := make([]byte, frameSize)
			n, err := wrapped.pipe.wire.Read(packet[1:])
			if err != nil {
				return
			}
			packet[0] = gattData
			if err := gatt.write(ctx, packet[:n+1]); err != nil {
				wrapped.fail(fmt.Errorf("GATT WriteValue: %w", err))
				return
			}
		}
	}()
	go func() {
		defer wrapped.Close()
		err := pollGatt(ctx, func(ctx context.Context) ([]byte, error) {
			packet, err := gatt.read(ctx, gatt.tx)
			if err == nil && len(packet) > frameSize {
				return nil, errors.New("GATT frame exceeds negotiated capacity")
			}
			return packet, err
		}, func(payload []byte) error {
			return pushGattPayload(wrapped.pipe.wire, payload)
		})
		if err != nil {
			wrapped.fail(fmt.Errorf("GATT ReadValue: %w", err))
		}
	}()
	go func() {
		<-ctx.Done()
		traceGATT("control context ended: %v", ctx.Err())
		_ = wrapped.Close()
	}()
	return wrapped, nil
}

func rediscoverGATT(parent context.Context, token string) (string, func(), error) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	found := make(chan string, 1)
	scanner, err := (Provider{}).StartScan(parent, func(peer Observation) {
		if peer.Metadata.Token == token {
			select {
			case found <- peer.Endpoint:
			default:
			}
		}
	}, nil)
	if err != nil {
		cancel()
		return "", nil, err
	}
	stop := func() { cancel(); _ = scanner.Close() }
	select {
	case endpoint := <-found:
		traceGATT("reobserved control endpoint %s", endpoint)
		return endpoint, stop, nil
	case <-ctx.Done():
		stop()
		return "", nil, fmt.Errorf("%w: %w", ErrPeerExpired, ctx.Err())
	}
}

// Back off empty ATT reads so idle control does not monopolize the shared
// Bluetooth/Wi-Fi radio during P2P negotiation. Payload resumes polling at full
// speed; the maximum idle delay only adds up to half a second to a new reply.
func pollGatt(ctx context.Context, read func(context.Context) ([]byte, error), deliver func([]byte) error) error {
	idle := 12 * time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		packet, err := read(ctx)
		if err != nil {
			return err
		}
		if err := checkGattPacket(packet); err != nil {
			return err
		}
		switch packet[0] {
		case gattData:
			idle = 12 * time.Millisecond
			if err := deliver(packet[1:]); err != nil {
				return err
			}
		case gattIdle:
			if err := sleepGatt(ctx, idle); err != nil {
				return err
			}
			idle = min(500*time.Millisecond, idle*2)
		default:
			return nil
		}
	}
}

func (Provider) ReadGattMetadata(ctx context.Context, endpoint string) (_ Metadata, resultErr error) {
	defer func() { resultErr = classifyBluetoothError(resultErr) }()
	if err := acquireGatt(ctx); err != nil {
		return Metadata{}, fmt.Errorf("metadata gate: %w", err)
	}
	defer releaseGatt()
	gatt, err := openRemoteGATT(ctx, endpoint)
	if err != nil {
		return Metadata{}, fmt.Errorf("metadata connect: %w", err)
	}
	defer gatt.close()
	data, err := gatt.read(ctx, gatt.metadata)
	if err != nil {
		return Metadata{}, fmt.Errorf("metadata read: %w", err)
	}
	var metadata Metadata
	if len(data) > 192 || json.Unmarshal(data, &metadata) != nil ||
		len(metadata.Token) == 0 || len(metadata.Token) > 64 ||
		len(metadata.Name) > 48 || !utf8.ValidString(metadata.Name) {
		return Metadata{}, errors.New("invalid Nearby BLE metadata")
	}
	return metadata, nil
}

func includesUUID(uuids []string) bool {
	for _, uuid := range uuids {
		if strings.EqualFold(uuid, GattUUID) {
			return true
		}
	}
	return false
}

func sleepGatt(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
