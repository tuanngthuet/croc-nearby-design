//go:build windows

package discovery

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/net/ipv4"
	"golang.org/x/sys/windows"
)

const (
	winIPProtoIP  = 0
	winIPPktInfo  = 19
	winWSAMSGSize = 56
)

var (
	wsaIDWSARecvMsg = windows.GUID{
		Data1: 0xf689d7c8,
		Data2: 0x6f1f,
		Data3: 0x436b,
		Data4: [8]byte{0x8a, 0x53, 0xe5, 0x4f, 0xe3, 0x51, 0xc3, 0x22},
	}
	modWS2_32                 = syscall.NewLazyDLL("ws2_32.dll")
	procWSAGetOverlappedResult = modWS2_32.NewProc("WSAGetOverlappedResult")
)

type wsaMsg struct {
	Name        *syscall.RawSockaddrInet4
	NameLen     int32
	_           [4]byte
	Buffers     *syscall.WSABuf
	BufferCount uint32
	_           [4]byte
	Control     syscall.WSABuf
	Flags       uint32
	_           [4]byte
}

type wsaCMsgHdr struct {
	Len   uintptr
	Level int32
	Type  int32
}

type inPktInfo struct {
	Addr    [4]byte
	IfIndex uint32
}

type platformMulticastState struct {
	wsaRecvMsg uintptr
	stopEvent  windows.Handle
	closeOnce  sync.Once
}

func initPlatformMulticast(conn *net.UDPConn, _ *ipv4.PacketConn) (platformMulticastState, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return platformMulticastState{}, err
	}
	var (
		sockErr   error
		recvMsgFn uintptr
	)
	err = raw.Control(func(fd uintptr) {
		if e := windows.SetsockoptInt(windows.Handle(fd), winIPProtoIP, winIPPktInfo, 1); e != nil {
			sockErr = fmt.Errorf("enable IP_PKTINFO: %w", e)
			return
		}
		var returned uint32
		if e := windows.WSAIoctl(
			windows.Handle(fd),
			windows.SIO_GET_EXTENSION_FUNCTION_POINTER,
			(*byte)(unsafe.Pointer(&wsaIDWSARecvMsg)),
			uint32(unsafe.Sizeof(wsaIDWSARecvMsg)),
			(*byte)(unsafe.Pointer(&recvMsgFn)),
			uint32(unsafe.Sizeof(recvMsgFn)),
			&returned,
			nil,
			0,
		); e != nil {
			sockErr = fmt.Errorf("lookup WSARecvMsg: %w", e)
			return
		}
	})
	if err != nil {
		return platformMulticastState{}, err
	}
	if sockErr != nil {
		return platformMulticastState{}, sockErr
	}
	if recvMsgFn == 0 {
		return platformMulticastState{}, errors.New("WSARecvMsg pointer unavailable")
	}
	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return platformMulticastState{}, err
	}
	return platformMulticastState{
		wsaRecvMsg: recvMsgFn,
		stopEvent:  stopEvent,
	}, nil
}

func (t *multicastTransport) closePlatform() {
	t.platform.closeOnce.Do(func() {
		if t.platform.stopEvent != 0 {
			_ = windows.SetEvent(t.platform.stopEvent)
			_ = windows.CloseHandle(t.platform.stopEvent)
			t.platform.stopEvent = 0
		}
	})
}

func (t *multicastTransport) sendOnInterface(index int, iface NetworkInterface, payload []byte) error {
	if err := t.packet.SetMulticastInterface(&net.Interface{Index: index, Name: iface.Name}); err != nil {
		return err
	}
	_, err := t.packet.WriteTo(payload, nil, t.group)
	return err
}

func (t *multicastTransport) readPacket(deadline time.Time, buffer []byte) (n int, dst net.IP, ifIndex int, src net.IP, timeout bool, err error) {
	waitDur := time.Until(deadline)
	if waitDur <= 0 {
		return 0, nil, 0, nil, true, nil
	}
	raw, err := t.conn.SyscallConn()
	if err != nil {
		return 0, nil, 0, nil, false, err
	}
	ioEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, nil, 0, nil, false, err
	}
	defer windows.CloseHandle(ioEvent)

	var (
		srcAddr    syscall.RawSockaddrInet4
		controlBuf [128]byte
		dataBuf    = syscall.WSABuf{
			Len: uint32(len(buffer)),
			Buf: &buffer[0],
		}
		msg = wsaMsg{
			Name:        &srcAddr,
			NameLen:     int32(unsafe.Sizeof(srcAddr)),
			Buffers:     &dataBuf,
			BufferCount: 1,
			Control: syscall.WSABuf{
				Len: uint32(len(controlBuf)),
				Buf: &controlBuf[0],
			},
		}
		overlapped windows.Overlapped
		received   uint32
		callErr    error
		timedOut   bool
	)
	overlapped.HEvent = ioEvent

	ctrlErr := raw.Control(func(fd uintptr) {
		r1, _, errno := syscall.SyscallN(
			t.platform.wsaRecvMsg,
			fd,
			uintptr(unsafe.Pointer(&msg)),
			uintptr(unsafe.Pointer(&received)),
			uintptr(unsafe.Pointer(&overlapped)),
			0,
		)
		if r1 != 0 {
			if errno != windows.ERROR_IO_PENDING {
				callErr = errno
				return
			}
			ms := uint32(waitDur.Milliseconds())
			if ms == 0 {
				ms = 1
			}
			handles := []windows.Handle{ioEvent}
			if t.platform.stopEvent != 0 {
				handles = append(handles, t.platform.stopEvent)
			}
			event, waitErr := windows.WaitForMultipleObjects(handles, false, ms)
			if waitErr != nil {
				_ = windows.CancelIoEx(windows.Handle(fd), &overlapped)
				var flags uint32
				_, _, _ = procWSAGetOverlappedResult.Call(
					fd,
					uintptr(unsafe.Pointer(&overlapped)),
					uintptr(unsafe.Pointer(&received)),
					1,
					uintptr(unsafe.Pointer(&flags)),
				)
				callErr = waitErr
				return
			}
			switch event {
			case windows.WAIT_OBJECT_0:
				var flags uint32
				ok, _, resErr := procWSAGetOverlappedResult.Call(
					fd,
					uintptr(unsafe.Pointer(&overlapped)),
					uintptr(unsafe.Pointer(&received)),
					0,
					uintptr(unsafe.Pointer(&flags)),
				)
				if ok == 0 {
					callErr = resErr
				}
			case windows.WAIT_OBJECT_0 + 1:
				_ = windows.CancelIoEx(windows.Handle(fd), &overlapped)
				var flags uint32
				_, _, _ = procWSAGetOverlappedResult.Call(
					fd,
					uintptr(unsafe.Pointer(&overlapped)),
					uintptr(unsafe.Pointer(&received)),
					1,
					uintptr(unsafe.Pointer(&flags)),
				)
				callErr = net.ErrClosed
			case uint32(windows.WAIT_TIMEOUT):
				_ = windows.CancelIoEx(windows.Handle(fd), &overlapped)
				var flags uint32
				_, _, _ = procWSAGetOverlappedResult.Call(
					fd,
					uintptr(unsafe.Pointer(&overlapped)),
					uintptr(unsafe.Pointer(&received)),
					1,
					uintptr(unsafe.Pointer(&flags)),
				)
				timedOut = true
			default:
				_ = windows.CancelIoEx(windows.Handle(fd), &overlapped)
				callErr = errors.New("unexpected multicast wait status")
			}
		}
	})
	if ctrlErr != nil {
		return 0, nil, 0, nil, false, ctrlErr
	}
	if timedOut {
		return 0, nil, 0, nil, true, nil
	}
	if callErr != nil {
		return 0, nil, 0, nil, false, callErr
	}

	dst, ifIndex = parseWindowsPktInfo(controlBuf[:msg.Control.Len])
	src = net.IPv4(srcAddr.Addr[0], srcAddr.Addr[1], srcAddr.Addr[2], srcAddr.Addr[3])
	return int(received), dst, ifIndex, src, false, nil
}

func parseWindowsPktInfo(control []byte) (net.IP, int) {
	const hdrSize = int(unsafe.Sizeof(wsaCMsgHdr{}))
	const infoSize = 8
	for offset := 0; offset+hdrSize <= len(control); {
		hdr := (*wsaCMsgHdr)(unsafe.Pointer(&control[offset]))
		cmsgLen := int(hdr.Len)
		if cmsgLen < hdrSize || offset+cmsgLen > len(control) {
			break
		}
		if hdr.Level == winIPProtoIP && hdr.Type == winIPPktInfo && cmsgLen >= hdrSize+infoSize {
			data := control[offset+hdrSize : offset+hdrSize+infoSize]
			dst := net.IPv4(data[0], data[1], data[2], data[3])
			ifIndex := int(binary.LittleEndian.Uint32(data[4:8]))
			return dst, ifIndex
		}
		// WSA_CMSGHDR_ALIGN aligns to pointer size (8 bytes on amd64).
		align := int(unsafe.Sizeof(uintptr(0)))
		step := (cmsgLen + align - 1) &^ (align - 1)
		if step <= 0 {
			break
		}
		offset += step
	}
	return nil, 0
}
