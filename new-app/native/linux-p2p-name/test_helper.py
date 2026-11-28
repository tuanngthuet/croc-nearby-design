import unittest
from unittest.mock import patch
import helper


class Properties:
    def __init__(self, values):
        self.values, self.writes = values, []

    def Get(self, interface, key, **kwargs):
        return self.values[key]

    def Set(self, interface, key, value, **kwargs):
        self.writes.append((interface, key, str(value)))
        self.values[key] = value

    def GetAllDevices(self, **kwargs):
        return ["/nm/p2p", "/nm/ethernet"]


class Bus:
    def __init__(self, name=""):
        self.objects = {
            "/org/freedesktop/NetworkManager": Properties({}),
            "/nm/p2p": Properties({"DeviceType": 30, "Interface": "p2p-dev-wlan0"}),
            "/nm/ethernet": Properties({"DeviceType": 1}),
            "/fi/w1/wpa_supplicant1": Properties({"Interfaces": ["/wifi", "/unrelated"]}),
            "/wifi": Properties({"Ifname": "wlan0", "DeviceName": name}),
            "/unrelated": Properties({"Ifname": "wlan9", "DeviceName": ""}),
        }

    def get_object(self, service, path):
        return self.objects[str(path)]


class TestNameHelper(unittest.TestCase):
    def test_only_initializes_empty_nm_p2p_name(self):
        bus = Bus()
        with patch.object(helper.dbus, "Interface", lambda obj, iface: obj), patch.object(helper.socket, "gethostname", lambda: "ThinkBook"):
            self.assertEqual(helper.p2p_names(bus)["state"], "missing_name")
            self.assertFalse(bus.objects["/wifi"].writes)
            self.assertEqual(helper.p2p_names(bus, True)["state"], "available")
            self.assertEqual(bus.objects["/wifi"].writes, [(helper.WPA + ".Interface.WPS", "DeviceName", "ThinkBook")])
            self.assertFalse(bus.objects["/unrelated"].writes)

    def test_preserves_existing_os_name(self):
        bus = Bus("My custom P2P name")
        with patch.object(helper.dbus, "Interface", lambda obj, iface: obj):
            self.assertEqual(helper.p2p_names(bus, True)["name"], "My custom P2P name")
            self.assertFalse(bus.objects["/wifi"].writes)

    def test_device_name_has_valid_bounded_utf8(self):
        for name in ["", "\n\x00", "Máy tính của Tuấn " * 10, "🐊" * 20]:
            result = helper.device_name(name)
            self.assertTrue(result)
            self.assertLessEqual(len(result.encode("utf-8")), 32)
            self.assertFalse(any(ord(c) < 32 for c in result))


if __name__ == "__main__":
    unittest.main()
