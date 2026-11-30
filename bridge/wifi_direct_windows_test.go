//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestBuildWindowsWPA2ProfileXML(t *testing.T) {
	xmlStr, err := buildWindowsWPA2ProfileXML("Croc-Temp-1234", "DIRECT-xy-Croc-Test", `pass&<>"'123`)
	if err != nil {
		t.Fatalf("buildWindowsWPA2ProfileXML failed: %v", err)
	}
	if !strings.Contains(xmlStr, "<connectionMode>manual</connectionMode>") {
		t.Fatal("expected manual connectionMode")
	}
	if !strings.Contains(xmlStr, "<nonBroadcast>true</nonBroadcast>") {
		t.Fatal("expected nonBroadcast true")
	}
	if !strings.Contains(xmlStr, "<keyMaterial>pass&amp;&lt;&gt;&#34;&#39;123</keyMaterial>") {
		t.Fatalf("expected XML-escaped keyMaterial, got:\n%s", xmlStr)
	}
	if _, err := buildWindowsWPA2ProfileXML("Croc", "", "12345678"); err == nil {
		t.Fatal("expected empty SSID rejection")
	}
	if _, err := buildWindowsWPA2ProfileXML("Croc", "DIRECT-xy-Croc", "short"); err == nil {
		t.Fatal("expected short PSK rejection")
	}
}

func TestWindowsWiFiDirectStatusProbe(t *testing.T) {
	status := wifiDirectStatus()
	switch status {
	case "available", "radio_off", "hardware_blocked", "unsupported", "unavailable":
		t.Logf("Windows Wi-Fi Direct station status: %s", status)
	default:
		t.Fatalf("unexpected wifiDirectStatus: %q", status)
	}
}
