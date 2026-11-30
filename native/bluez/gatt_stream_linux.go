package bluez

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const gattPayload = 19 // Legacy peers use ATT MTU 23, minus headers and opcode.
const gattMaxFrame = 512

// Use one bound for both ATT Write Request (MTU-3) and Read Response (MTU-1).
// Never infer a larger MTU from the peer's advertised application capacity.
func gattFrameLimit(mtu uint16) int {
	if mtu < 23 {
		return gattPayload + 1
	}
	return min(int(mtu)-3, gattMaxFrame)
}

func gattOpenFrame(size int) []byte {
	return []byte{gattOpen, byte(size), byte(size >> 8)}
}

func gattOpenLimit(packet []byte, mtu uint16) int {
	if len(packet) == 1 {
		return gattPayload + 1
	}
	return min(int(packet[1])|int(packet[2])<<8, gattFrameLimit(mtu))
}

const (
	gattOpen byte = iota + 1
	gattData
	gattEnd
	gattIdle
)

// gattPipe adapts ordered ATT requests to a deadline-aware stream. A bounded
// queue supplies backpressure and ATT requests are acknowledged individually.
type gattPipe struct {
	wire       net.Conn
	stream     net.Conn
	incoming   chan []byte
	wireClosed chan struct{}
	done       chan struct{}
	sendOnce   sync.Once
	closeOnce  sync.Once
}

func newGattPipe() *gattPipe {
	stream, wire := net.Pipe()
	p := &gattPipe{
		wire: wire, stream: stream, incoming: make(chan []byte, 16),
		wireClosed: make(chan struct{}), done: make(chan struct{}),
	}
	go p.feed()
	return p
}

func (p *gattPipe) feed() {
	for {
		select {
		case <-p.done:
			return
		case payload := <-p.incoming:
			if _, err := p.wire.Write(payload); err != nil {
				return
			}
		}
	}
}

func (p *gattPipe) put(pdu []byte) bool {
	select {
	case <-p.done:
		return false
	default:
	}
	payload := append([]byte(nil), pdu...)
	select {
	case p.incoming <- payload:
		return true
	default:
		return false
	}
}

func (p *gattPipe) finishSending() {
	p.sendOnce.Do(func() { close(p.wireClosed) })
}

func (p *gattPipe) close() {
	p.closeOnce.Do(func() {
		close(p.done)
		_ = p.wire.Close()
		_ = p.stream.Close()
	})
}

type serverGattConn struct {
	frameSize    int
	device       dbus.ObjectPath
	pipe         *gattPipe
	outgoing     chan []byte
	lastActivity time.Time
}

func newServerGattConn(device dbus.ObjectPath, limits ...int) *serverGattConn {
	size := gattPayload + 1
	if len(limits) > 0 {
		size = limits[0]
	}
	c := &serverGattConn{frameSize: size, device: device, pipe: newGattPipe(), outgoing: make(chan []byte, 16)}
	go c.drain()
	return c
}

func (c *serverGattConn) drain() {
	defer c.pipe.finishSending()
	for {
		packet := make([]byte, c.frameSize)
		n, err := c.pipe.wire.Read(packet[1:])
		if n > 0 {
			packet[0] = gattData
			select {
			case c.outgoing <- packet[:n+1]:
			case <-c.pipe.done:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (c *serverGattConn) pull() []byte {
	select {
	case packet := <-c.outgoing:
		return packet
	default:
	}
	select {
	case <-c.pipe.wireClosed:
		// Check the queue again to cover a last frame before close_notify.
		select {
		case packet := <-c.outgoing:
			return packet
		default:
			return []byte{gattEnd}
		}
	default:
		return []byte{gattIdle}
	}
}

type clientGattConn struct {
	pipe  *gattPipe
	close func()
	once  sync.Once
	mu    sync.Mutex
	cause error
}

func (c *clientGattConn) result(n int, err error) (int, error) {
	if err != nil {
		c.mu.Lock()
		err = errors.Join(err, c.cause)
		c.mu.Unlock()
	}
	return n, err
}
func (c *clientGattConn) fail(err error) {
	traceGATT("control bearer failed: %v", err)
	c.mu.Lock()
	if c.cause == nil {
		c.cause = err
	}
	c.mu.Unlock()
	c.Close()
}
func (c *clientGattConn) Read(p []byte) (int, error)  { return c.result(c.pipe.stream.Read(p)) }
func (c *clientGattConn) Write(p []byte) (int, error) { return c.result(c.pipe.stream.Write(p)) }
func (c *clientGattConn) LocalAddr() net.Addr         { return gattAddress("local") }
func (c *clientGattConn) RemoteAddr() net.Addr        { return gattAddress("remote") }
func (c *clientGattConn) SetDeadline(t time.Time) error {
	return c.pipe.stream.SetDeadline(t)
}
func (c *clientGattConn) SetReadDeadline(t time.Time) error {
	return c.pipe.stream.SetReadDeadline(t)
}
func (c *clientGattConn) SetWriteDeadline(t time.Time) error {
	return c.pipe.stream.SetWriteDeadline(t)
}
func (c *clientGattConn) Close() error {
	c.once.Do(func() { c.pipe.close(); c.close() })
	return nil
}

func checkGattPacket(packet []byte) error {
	if len(packet) == 0 || len(packet) > gattMaxFrame {
		return errors.New("invalid Nearby GATT frame length")
	}
	switch packet[0] {
	case gattOpen:
		if len(packet) == 1 {
			return nil
		}
		if len(packet) == 3 {
			size := int(packet[1]) | int(packet[2])<<8
			if size >= gattPayload+1 && size <= gattMaxFrame {
				return nil
			}
		}
	case gattEnd, gattIdle:
		if len(packet) == 1 {
			return nil
		}
	case gattData:
		if len(packet) > 1 {
			return nil
		}
	}
	return errors.New("invalid Nearby GATT frame")
}

func pushGattPayload(conn net.Conn, data []byte) error {
	written, err := conn.Write(data)
	if err == nil && written != len(data) {
		return io.ErrShortWrite
	}
	return err
}
