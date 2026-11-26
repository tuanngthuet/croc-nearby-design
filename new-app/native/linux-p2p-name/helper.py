#!/usr/bin/python3
"""D-Bus helper: initialize only an empty P2P/WPS name from the OS hostname.

No caller-supplied path, command, name, radio switch or network credentials.
NetworkManager and wpa_supplicant retain ownership of network configuration.
"""
import os
import socket
import time
import unicodedata

import dbus
import dbus.service
from dbus.mainloop.glib import DBusGMainLoop
from gi.repository import GLib

SERVICE = "io.github.tuanngthuet.Croc.P2PName"
PATH = "/io/github/tuanngthuet/Croc/P2PName"
NM = "org.freedesktop.NetworkManager"
WPA = "fi.w1.wpa_supplicant1"
PROPERTIES = "org.freedesktop.DBus.Properties"


def device_name(hostname):
    value = "".join(c for c in hostname if not unicodedata.category(c).startswith("C")).strip()
    return (value or "Linux").encode("utf-8")[:32].decode("utf-8", errors="ignore")


def p2p_names(bus, ensure=False):
    def properties(service, path):
        return dbus.Interface(bus.get_object(service, path), PROPERTIES)

    manager = bus.get_object(NM, "/org/freedesktop/NetworkManager")
    devices = dbus.Interface(manager, NM).GetAllDevices(timeout=2)
    interfaces = set()
    for path in devices:
        device = properties(NM, path)
        if int(device.Get(NM + ".Device", "DeviceType", timeout=2)) == 30:
            name = str(device.Get(NM + ".Device", "Interface", timeout=2))
            interfaces.add(name)
            if name.startswith("p2p-dev-"):
                interfaces.add(name[len("p2p-dev-"):])
    paths = properties(WPA, "/fi/w1/wpa_supplicant1").Get(WPA, "Interfaces", timeout=2)
    names = []
    for path in paths:
        props = properties(WPA, path)
        if str(props.Get(WPA + ".Interface", "Ifname", timeout=2)) not in interfaces:
            continue
        name = str(props.Get(WPA + ".Interface.WPS", "DeviceName", timeout=2))
        if ensure and not name.strip():
            name = device_name(socket.gethostname())
            props.Set(WPA + ".Interface.WPS", "DeviceName", dbus.String(name), timeout=2)
            name = str(props.Get(WPA + ".Interface.WPS", "DeviceName", timeout=2))
        names.append(name)
    if not names:
        return {"state": "unavailable"}
    return {"state": "available" if all(n.strip() for n in names) else "missing_name", "name": names[0]}


class NameService(dbus.service.Object):
    def __init__(self, bus, loop):
        self.bus, self.loop = bus, loop
        self.last_use = time.monotonic()
        self.owner = dbus.service.BusName(SERVICE, bus=bus, do_not_queue=True)
        super().__init__(self.owner, PATH)
        GLib.timeout_add_seconds(10, self.expire)

    def expire(self):
        if time.monotonic() - self.last_use > 60:
            self.loop.quit()
            return False
        return True

    def status(self, ensure):
        self.last_use = time.monotonic()
        try:
            return p2p_names(self.bus, ensure)
        except dbus.DBusException:
            return {"state": "unavailable"}

    @dbus.service.method(SERVICE, in_signature="", out_signature="a{ss}")
    def GetStatus(self):
        return self.status(False)

    @dbus.service.method(SERVICE, in_signature="", out_signature="a{ss}")
    def EnsureName(self):
        return self.status(True)


if __name__ == "__main__":
    if os.geteuid() != 0:
        raise SystemExit("Install the system D-Bus helper; do not run it as the desktop application.")
    DBusGMainLoop(set_as_default=True)
    loop = GLib.MainLoop()
    service = NameService(dbus.SystemBus(), loop)
    loop.run()
