package discovery

import (
	"encoding/hex"
	"errors"
)

// BLEServiceUUID is private to Croc, not a Bluetooth SIG company/service ID.
const BLEServiceUUID = "c0de0001-7b4a-48f9-9c2d-8f0a4b1e0101"
const BLEAdvertisementVersion byte = 1
const BLEAdvertisementSize = 10

// A 128-bit Service Data AD structure costs 18 bytes, plus the 3-byte Flags
// structure. This leaves ten bytes in a legacy 31-byte advertisement. Names
// are optional scan-response data; discovery must not open a GATT connection.
// The eight bytes are a correlation marker (stable for a device UUID), not a key or
// proof of identity. Authentication still requires Croc PAKE.
func EncodeBLEAdvertisement(token string, wifiDirect bool) ([]byte, error) {
	raw, err := hex.DecodeString(token)
	if err != nil || len(raw) != 8 {
		return nil, errors.New("BLE discovery token must contain eight bytes")
	}
	data := make([]byte, BLEAdvertisementSize)
	data[0] = BLEAdvertisementVersion
	if wifiDirect {
		data[1] = 1
	}
	copy(data[2:], raw)
	return data, nil
}

func DecodeBLEAdvertisement(data []byte) (token string, wifiDirect bool, err error) {
	if len(data) != BLEAdvertisementSize || data[0] != BLEAdvertisementVersion || data[1]&^byte(1) != 0 {
		return "", false, errors.New("unsupported or malformed Croc BLE advertisement")
	}
	return hex.EncodeToString(data[2:]), data[1]&1 != 0, nil
}
