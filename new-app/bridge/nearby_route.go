package main

import "errors"

// Explicit UI choices must not fall back to the other discovery transport.
func connectionRoute(route, lan, ble string) (string, string, error) {
	switch route {
	case "":
		return lan, ble, nil
	case "lan":
		if lan != "" {
			return lan, "", nil
		}
		return "", "", errors.New("Thiết bị không còn trong LAN. Hãy tìm lại thiết bị.")
	case "ble_wifi_direct":
		if ble != "" {
			return "", ble, nil
		}
		return "", "", errors.New("Thiết bị không còn được tìm thấy qua BLE. Hãy tìm lại thiết bị.")
	default:
		return "", "", errors.New("Phương thức kết nối không hợp lệ.")
	}
}

// Capability describes protocol support, independently of enabled radio switches.
func supportsWiFiDirect(status string) bool {
	switch status {
	case "available", "radio_off", "hardware_blocked", "permission_denied", "location_off":
		return true
	default:
		return false
	}
}
