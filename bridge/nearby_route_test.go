package main

import "testing"

func TestExplicitConnectionRouteDoesNotUseAnotherTransport(t *testing.T) {
	for _, test := range []struct {
		route, lan, ble, wantLAN, wantBLE string
		fail                              bool
	}{
		{"lan", "192.168.1.2:1234", "/ble/phone", "192.168.1.2:1234", "", false},
		{"ble_wifi_direct", "192.168.1.2:1234", "/ble/phone", "", "/ble/phone", false},
		{"lan", "", "/ble/phone", "", "", true},
		{"ble_wifi_direct", "192.168.1.2:1234", "", "", "", true},
		{"invalid", "192.168.1.2:1234", "/ble/phone", "", "", true},
	} {
		lan, ble, err := connectionRoute(test.route, test.lan, test.ble)
		if lan != test.wantLAN || ble != test.wantBLE || (err != nil) != test.fail {
			t.Fatalf("%s: got %q, %q, %v", test.route, lan, ble, err)
		}
	}
}

func TestWiFiDirectCapabilitySurvivesDisabledPrerequisites(t *testing.T) {
	for _, state := range []string{"available", "radio_off", "hardware_blocked", "permission_denied", "location_off"} {
		if !supportsWiFiDirect(state) {
			t.Fatalf("lost protocol support while %s", state)
		}
	}
	for _, state := range []string{"unavailable", "unsupported", ""} {
		if supportsWiFiDirect(state) {
			t.Fatalf("claimed protocol support while %s", state)
		}
	}
}
