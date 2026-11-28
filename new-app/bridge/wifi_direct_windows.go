//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/schollz/croc/v11/src/engine"
	"golang.org/x/sys/windows"
)

const (
	wlanClientVersionVista = 2

	wlanIntfOpcodeInterfaceState    = 6
	wlanIntfOpcodeCurrentConnection = 7
	wlanIntfOpcodeRadioState        = 11

	wlanInterfaceStateConnected = 1

	wlanConnectionModeProfile = 0
	dot11BssTypeInfrastructure = 1

	dot11RadioStateOn  = 1
	dot11RadioStateOff = 2
)

var (
	modWlanAPI             = syscall.NewLazyDLL("wlanapi.dll")
	procWlanOpenHandle     = modWlanAPI.NewProc("WlanOpenHandle")
	procWlanCloseHandle    = modWlanAPI.NewProc("WlanCloseHandle")
	procWlanEnumInterfaces = modWlanAPI.NewProc("WlanEnumInterfaces")
	procWlanFreeMemory     = modWlanAPI.NewProc("WlanFreeMemory")
	procWlanQueryInterface = modWlanAPI.NewProc("WlanQueryInterface")
	procWlanSetProfile     = modWlanAPI.NewProc("WlanSetProfile")
	procWlanDeleteProfile  = modWlanAPI.NewProc("WlanDeleteProfile")
	procWlanConnect        = modWlanAPI.NewProc("WlanConnect")
	procWlanDisconnect     = modWlanAPI.NewProc("WlanDisconnect")
)

type wlanInterfaceInfo struct {
	InterfaceGUID        windows.GUID
	InterfaceDescription [256]uint16
	State                uint32
}

type wlanInterfaceInfoList struct {
	NumberOfItems uint32
	Index         uint32
	InterfaceInfo [1]wlanInterfaceInfo
}

type wlanPhyRadioState struct {
	PhyIndex      uint32
	SoftwareState uint32
	HardwareState uint32
}

type wlanRadioState struct {
	NumberOfPhys  uint32
	PhyRadioState [64]wlanPhyRadioState
}

type wlanConnectionParameters struct {
	ConnectionMode uint32
	Profile        *uint16
	Dot11Ssid      uintptr
	DesiredBssid   uintptr
	Dot11BssType   uint32
	Flags          uint32
}

// Prefix of WLAN_CONNECTION_ATTRIBUTES: isState (uint32), wlanConnectionMode (uint32), strProfileName ([256]uint16).
type wlanConnectionAttributesHeader struct {
	IsState            uint32
	WlanConnectionMode uint32
	ProfileName        [256]uint16
}

type windowsStationOffer struct {
	SSID string `json:"ssid"`
	PSK  string `json:"psk"`
}

func (o windowsStationOffer) valid() bool {
	return len([]byte(o.SSID)) > 0 && len([]byte(o.SSID)) <= 32 && len(o.PSK) >= 8 && len(o.PSK) <= 63
}

type windowsWiFiDirect struct{}

func installWiFiDirect(e *engine.Engine) { e.SetWiFiDirectProvider(windowsWiFiDirect{}) }

func wifiDirectHostStatus() string {
	lib, err := loadWinBLE()
	if err != nil || lib.wfdProbe == nil {
		return "unsupported"
	}
	var buf [64]byte
	r1, _, _ := lib.wfdProbe.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r1 == 0 {
		return "unsupported"
	}
	return string(buf[:r1])
}
func wifiDirectNameStatus() string { return "available" }

func wifiDirectStatus() string {
	handle, guid, _, state, err := openPrimaryWlanInterface()
	if err != nil {
		if errors.Is(err, errNoWlanInterface) {
			return "unsupported"
		}
		return "unavailable"
	}
	defer wlanCloseHandle(handle)
	_ = state
	radioStatus := queryWlanRadioStatus(handle, &guid)
	if radioStatus != "" {
		return radioStatus
	}
	return "available"
}

func (windowsWiFiDirect) CanHost() bool    { return wifiDirectHostStatus() == "available" }
func (windowsWiFiDirect) PreferHost() bool { return false }

func (windowsWiFiDirect) WiFiDirectHint(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	status := wifiDirectStatus()
	if status != "available" {
		return "", errors.New("Windows Wi-Fi adapter is not ready (" + status + ")")
	}
	return `{"s":true}`, nil
}

func (windowsWiFiDirect) Host(ctx context.Context) (engine.WiFiDirectNetwork, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lib, err := loadWinBLE()
	if err != nil || lib.wfdStartAP == nil {
		return nil, errors.New("Windows Wi-Fi Direct Legacy AP provider unavailable")
	}
	offer, err := generateWindowsGroupOffer()
	if err != nil {
		return nil, err
	}
	return &windowsLegacyAPNetwork{
		lib:   lib,
		offer: offer,
	}, nil
}

func generateWindowsGroupOffer() (windowsStationOffer, error) {
	var raw [20]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return windowsStationOffer{}, err
	}
	const letters = "abcdefghijklmnopqrstuvwxyz"
	xy := string([]byte{letters[int(raw[0])%len(letters)], letters[int(raw[1])%len(letters)]})
	ssid := "DIRECT-" + xy + "-Croc-" + hex.EncodeToString(raw[2:6])
	psk := hex.EncodeToString(raw[4:20]) // 32 hex chars
	return windowsStationOffer{SSID: ssid, PSK: psk}, nil
}

type windowsLegacyAPNetwork struct {
	lib       *winBLELibrary
	offer     windowsStationOffer
	ip        net.IP
	activated bool
	mu        sync.Mutex
	closeOnce sync.Once
}

func (n *windowsLegacyAPNetwork) DeviceAddress() string {
	v, _ := json.Marshal(n.offer)
	return string(v)
}

func (n *windowsLegacyAPNetwork) LocalIP() net.IP {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ip
}

func (n *windowsLegacyAPNetwork) Prepare(context.Context) error { return nil }

func (n *windowsLegacyAPNetwork) Activate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.activated {
		return nil
	}
	ssidBytes := append([]byte(n.offer.SSID), 0)
	pskBytes := append([]byte(n.offer.PSK), 0)
	r1, _, _ := n.lib.wfdStartAP.Call(
		uintptr(unsafe.Pointer(&ssidBytes[0])),
		uintptr(unsafe.Pointer(&pskBytes[0])),
	)
	if int32(r1) != 0 {
		return fmt.Errorf("Windows Wi-Fi Direct Legacy AP start failed (code=%d)", int32(r1))
	}
	n.activated = true
	return nil
}

func (n *windowsLegacyAPNetwork) Ready(ctx context.Context) error {
	if err := n.Activate(ctx); err != nil {
		return err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ip := findWindowsLegacyAPIPv4(); ip != nil {
			n.mu.Lock()
			n.ip = ip
			n.mu.Unlock()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (n *windowsLegacyAPNetwork) Close() error {
	n.closeOnce.Do(func() {
		n.mu.Lock()
		active := n.activated
		n.mu.Unlock()
		if active && n.lib != nil && n.lib.wfdStopAP != nil {
			_, _, _ = n.lib.wfdStopAP.Call()
		}
	})
	return nil
}

func findWindowsLegacyAPIPv4() net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		lower := strings.ToLower(iface.Name)
		isVirtual := strings.Contains(lower, "wi-fi direct") || strings.Contains(lower, "local area connection*")
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil {
				continue
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsUnspecified() || v4.IsLinkLocalUnicast() {
				continue
			}
			// Windows Wi-Fi Direct Legacy AP / ICS assigns 192.168.137.1 or 192.168.49.1.
			if (v4[0] == 192 && v4[1] == 168 && (v4[2] == 137 || v4[2] == 49)) || isVirtual {
				return v4
			}
		}
	}
	return nil
}

func (windowsWiFiDirect) Join(ctx context.Context, peer string) (engine.WiFiDirectNetwork, error) {
	var offer windowsStationOffer
	if err := json.Unmarshal([]byte(peer), &offer); err != nil || !offer.valid() {
		return nil, errors.New("Invalid authenticated Wi-Fi group credentials")
	}
	handle, guid, desc, _, err := openPrimaryWlanInterface()
	if err != nil {
		return nil, err
	}
	prior := queryCurrentWlanProfile(handle, &guid)
	var suffix [4]byte
	_, _ = rand.Read(suffix[:])
	profileName := "Croc-Temp-" + hex.EncodeToString(suffix[:])
	return &windowsStationNetwork{
		handle:      handle,
		guid:        guid,
		description: desc,
		offer:       offer,
		profileName: profileName,
		prior:       prior,
	}, nil
}

type windowsStationNetwork struct {
	handle       windows.Handle
	guid         windows.GUID
	description  string
	offer        windowsStationOffer
	profileName  string
	prior        string
	ip           net.IP
	activated    bool
	profileSaved bool
	mu           sync.Mutex
	closeOnce    sync.Once
}

func (n *windowsStationNetwork) DeviceAddress() string {
	v, _ := json.Marshal(n.offer)
	return string(v)
}

func (n *windowsStationNetwork) LocalIP() net.IP {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ip
}

func (n *windowsStationNetwork) Prepare(context.Context) error { return nil }

func (n *windowsStationNetwork) Activate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.activated {
		return nil
	}
	profileXML, err := buildWindowsWPA2ProfileXML(n.profileName, n.offer.SSID, n.offer.PSK)
	if err != nil {
		return err
	}
	xmlPtr, err := windows.UTF16PtrFromString(profileXML)
	if err != nil {
		return err
	}
	var reasonCode uint32
	r1, _, _ := procWlanSetProfile.Call(
		uintptr(n.handle),
		uintptr(unsafe.Pointer(&n.guid)),
		0,
		uintptr(unsafe.Pointer(xmlPtr)),
		0,
		1, // overwrite if a stale same-name temp profile exists
		0,
		uintptr(unsafe.Pointer(&reasonCode)),
	)
	if r1 != 0 {
		return fmt.Errorf("WlanSetProfile failed (err=%d reason=%d)", r1, reasonCode)
	}
	n.profileSaved = true
	if err := wlanConnectProfile(n.handle, &n.guid, n.profileName); err != nil {
		return err
	}
	n.activated = true
	return nil
}

func (n *windowsStationNetwork) Ready(ctx context.Context) error {
	if err := n.Activate(ctx); err != nil {
		return err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		current := queryCurrentWlanProfile(n.handle, &n.guid)
		if current == n.profileName {
			if ip := findUsableWiFiIPv4(); ip != nil {
				n.mu.Lock()
				n.ip = ip
				n.mu.Unlock()
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (n *windowsStationNetwork) Close() error {
	n.closeOnce.Do(func() {
		n.mu.Lock()
		activated := n.activated
		profileSaved := n.profileSaved
		n.mu.Unlock()

		// Disconnect and restore prior network only if our temporary profile still owns the radio.
		current := queryCurrentWlanProfile(n.handle, &n.guid)
		ownsRadio := activated && (current == n.profileName || current == "")
		if activated && current == n.profileName {
			_, _, _ = procWlanDisconnect.Call(uintptr(n.handle), uintptr(unsafe.Pointer(&n.guid)), 0)
		}
		if profileSaved {
			if namePtr, err := windows.UTF16PtrFromString(n.profileName); err == nil {
				_, _, _ = procWlanDeleteProfile.Call(
					uintptr(n.handle),
					uintptr(unsafe.Pointer(&n.guid)),
					uintptr(unsafe.Pointer(namePtr)),
					0,
				)
			}
		}
		if ownsRadio && n.prior != "" && n.prior != n.profileName {
			_ = wlanConnectProfile(n.handle, &n.guid, n.prior)
		}
		wlanCloseHandle(n.handle)
	})
	return nil
}

var errNoWlanInterface = errors.New("no Windows Wi-Fi interface available")

func openPrimaryWlanInterface() (windows.Handle, windows.GUID, string, uint32, error) {
	if err := modWlanAPI.Load(); err != nil {
		return 0, windows.GUID{}, "", 0, err
	}
	var negVersion uint32
	var handle windows.Handle
	r1, _, _ := procWlanOpenHandle.Call(
		uintptr(wlanClientVersionVista),
		0,
		uintptr(unsafe.Pointer(&negVersion)),
		uintptr(unsafe.Pointer(&handle)),
	)
	if r1 != 0 {
		return 0, windows.GUID{}, "", 0, fmt.Errorf("WlanOpenHandle failed (err=%d)", r1)
	}
	var listPtr *wlanInterfaceInfoList
	r1, _, _ = procWlanEnumInterfaces.Call(
		uintptr(handle),
		0,
		uintptr(unsafe.Pointer(&listPtr)),
	)
	if r1 != 0 || listPtr == nil {
		wlanCloseHandle(handle)
		return 0, windows.GUID{}, "", 0, errNoWlanInterface
	}
	defer procWlanFreeMemory.Call(uintptr(unsafe.Pointer(listPtr)))
	if listPtr.NumberOfItems == 0 {
		wlanCloseHandle(handle)
		return 0, windows.GUID{}, "", 0, errNoWlanInterface
	}
	items := unsafe.Slice(&listPtr.InterfaceInfo[0], listPtr.NumberOfItems)
	chosen := items[0]
	for _, item := range items {
		if item.State == wlanInterfaceStateConnected {
			chosen = item
			break
		}
	}
	desc := windows.UTF16ToString(chosen.InterfaceDescription[:])
	return handle, chosen.InterfaceGUID, desc, chosen.State, nil
}

func wlanCloseHandle(handle windows.Handle) {
	if handle != 0 {
		_, _, _ = procWlanCloseHandle.Call(uintptr(handle), 0)
	}
}

func queryWlanRadioStatus(handle windows.Handle, guid *windows.GUID) string {
	var dataSize uint32
	var dataPtr unsafe.Pointer
	var valueType uint32
	r1, _, _ := procWlanQueryInterface.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(guid)),
		uintptr(wlanIntfOpcodeRadioState),
		0,
		uintptr(unsafe.Pointer(&dataSize)),
		uintptr(unsafe.Pointer(&dataPtr)),
		uintptr(unsafe.Pointer(&valueType)),
	)
	if r1 != 0 || dataPtr == nil {
		return ""
	}
	defer procWlanFreeMemory.Call(uintptr(dataPtr))
	state := (*wlanRadioState)(dataPtr)
	count := state.NumberOfPhys
	if count > 64 {
		count = 64
	}
	if count == 0 {
		return ""
	}
	anyHardwareOff := false
	anySoftwareOff := false
	anyOn := false
	for i := uint32(0); i < count; i++ {
		phy := state.PhyRadioState[i]
		if phy.HardwareState == dot11RadioStateOff {
			anyHardwareOff = true
		} else if phy.SoftwareState == dot11RadioStateOff {
			anySoftwareOff = true
		} else if phy.SoftwareState == dot11RadioStateOn && phy.HardwareState == dot11RadioStateOn {
			anyOn = true
		}
	}
	if anyOn {
		return "available"
	}
	if anyHardwareOff {
		return "hardware_blocked"
	}
	if anySoftwareOff {
		return "radio_off"
	}
	return "available"
}

func queryCurrentWlanProfile(handle windows.Handle, guid *windows.GUID) string {
	var dataSize uint32
	var dataPtr unsafe.Pointer
	var valueType uint32
	r1, _, _ := procWlanQueryInterface.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(guid)),
		uintptr(wlanIntfOpcodeCurrentConnection),
		0,
		uintptr(unsafe.Pointer(&dataSize)),
		uintptr(unsafe.Pointer(&dataPtr)),
		uintptr(unsafe.Pointer(&valueType)),
	)
	if r1 != 0 || dataPtr == nil || dataSize < uint32(unsafe.Sizeof(wlanConnectionAttributesHeader{})) {
		return ""
	}
	defer procWlanFreeMemory.Call(uintptr(dataPtr))
	hdr := (*wlanConnectionAttributesHeader)(dataPtr)
	if hdr.IsState != wlanInterfaceStateConnected {
		return ""
	}
	return windows.UTF16ToString(hdr.ProfileName[:])
}

func wlanConnectProfile(handle windows.Handle, guid *windows.GUID, profileName string) error {
	namePtr, err := windows.UTF16PtrFromString(profileName)
	if err != nil {
		return err
	}
	params := wlanConnectionParameters{
		ConnectionMode: wlanConnectionModeProfile,
		Profile:        namePtr,
		Dot11BssType:   dot11BssTypeInfrastructure,
	}
	r1, _, _ := procWlanConnect.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(guid)),
		uintptr(unsafe.Pointer(&params)),
		0,
	)
	if r1 != 0 {
		return fmt.Errorf("WlanConnect failed (err=%d)", r1)
	}
	return nil
}

func buildWindowsWPA2ProfileXML(profileName, ssid, psk string) (string, error) {
	if profileName == "" || len([]byte(ssid)) == 0 || len([]byte(ssid)) > 32 || len(psk) < 8 || len(psk) > 63 {
		return "", errors.New("invalid Wi-Fi profile parameters")
	}
	escProfile, err := xmlEscapeText(profileName)
	if err != nil {
		return "", err
	}
	escPSK, err := xmlEscapeText(psk)
	if err != nil {
		return "", err
	}
	ssidHex := strings.ToUpper(hex.EncodeToString([]byte(ssid)))
	return fmt.Sprintf(`<?xml version="1.0"?>
<WLANProfile xmlns="http://www.microsoft.com/networking/WLAN/profile/v1">
  <name>%s</name>
  <SSIDConfig>
    <SSID>
      <hex>%s</hex>
    </SSID>
    <nonBroadcast>true</nonBroadcast>
  </SSIDConfig>
  <connectionType>ESS</connectionType>
  <connectionMode>manual</connectionMode>
  <MSM>
    <security>
      <authEncryption>
        <authentication>WPA2PSK</authentication>
        <encryption>AES</encryption>
        <useOneX>false</useOneX>
      </authEncryption>
      <sharedKey>
        <keyType>passPhrase</keyType>
        <protected>false</protected>
        <keyMaterial>%s</keyMaterial>
      </sharedKey>
    </security>
  </MSM>
</WLANProfile>`, escProfile, ssidHex, escPSK), nil
}

func xmlEscapeText(s string) (string, error) {
	var b strings.Builder
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		return "", err
	}
	return b.String(), nil
}

func findUsableWiFiIPv4() net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var fallback net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil {
				continue
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsUnspecified() || v4.IsLinkLocalUnicast() {
				continue
			}
			// Android P2P groups typically assign 192.168.49.x.
			if v4[0] == 192 && v4[1] == 168 && v4[2] == 49 {
				return v4
			}
			if fallback == nil && strings.Contains(strings.ToLower(iface.Name), "wi-fi") {
				fallback = v4
			}
		}
	}
	return fallback
}
