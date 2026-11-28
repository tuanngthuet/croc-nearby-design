package discovery

import (
	"bytes"
	"testing"
)

func TestBLEAdvertisementGoldenAndLegacyBudget(t *testing.T) {
	data, err := EncodeBLEAdvertisement("0011223344556677", true)
	want := []byte{1, 1, 0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77}
	if err != nil || !bytes.Equal(data, want) {
		t.Fatalf("got %x, %v", data, err)
	}
	if len(data)+18+3 > 31 {
		t.Fatal("beacon requires extended advertising")
	}
	token, direct, err := DecodeBLEAdvertisement(want)
	if err != nil || token != "0011223344556677" || !direct {
		t.Fatalf("decoded %s, %v, %v", token, direct, err)
	}
	service := NewService("test", 0, CapFileReceive)
	if _, err := EncodeBLEAdvertisement(service.DiscoveryToken(), false); err != nil {
		t.Fatal(err)
	}
}

func TestBLEAdvertisementRejectsUnknownAndMalformedData(t *testing.T) {
	for _, data := range [][]byte{nil, {1}, {1, 1, 0, 0, 0, 0, 0, 0, 0}, {2, 1, 0, 0, 0, 0, 0, 0, 0, 0}, {1, 2, 0, 0, 0, 0, 0, 0, 0, 0}} {
		if _, _, err := DecodeBLEAdvertisement(data); err == nil {
			t.Fatalf("accepted %x", data)
		}
	}
	for _, token := range []string{"", "001122", "gg11223344556677", "00112233445566778899aabbccddeeff"} {
		if _, err := EncodeBLEAdvertisement(token, true); err == nil {
			t.Fatalf("accepted token %q", token)
		}
	}
}

func FuzzBLEAdvertisement(f *testing.F) {
	f.Add([]byte{1, 1, 0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77})
	f.Fuzz(func(t *testing.T, data []byte) {
		token, direct, err := DecodeBLEAdvertisement(data)
		if err != nil {
			return
		}
		roundtrip, err := EncodeBLEAdvertisement(token, direct)
		if err != nil || !bytes.Equal(roundtrip, data) {
			t.Fatal("advertisement is not canonical")
		}
	})
}
