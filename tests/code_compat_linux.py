"""Smoke test the Linux C ABI against the pinned upstream croc CLI."""

import ctypes
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time


class Bridge:
    SIGNATURES = [
        ("APIVersion", [], ctypes.c_int),
        ("Create", [], ctypes.c_uint64),
        ("Destroy", [ctypes.c_uint64], None),
        ("SendByCode", [ctypes.c_uint64, ctypes.c_char_p], ctypes.c_void_p),
        ("ReceiveByCode", [ctypes.c_uint64, ctypes.c_char_p], ctypes.c_void_p),
        ("PollEvents", [ctypes.c_uint64, ctypes.c_int], ctypes.c_void_p),
        ("ReplyConsent", [ctypes.c_uint64, ctypes.c_char_p, ctypes.c_int], ctypes.c_int),
        ("FreeString", [ctypes.c_void_p], None),
    ]

    def __init__(self, path):
        library = ctypes.CDLL(path)
        for name, args, result in self.SIGNATURES:
            call = getattr(library, "CrocEngine" + name)
            call.argtypes, call.restype = args, result
            setattr(self, name, call)
        assert self.APIVersion() == 1
        self.handle = self.Create()

    def decode(self, pointer):
        try:
            return json.loads(ctypes.string_at(pointer))
        finally:
            self.FreeString(pointer)

    def start(self, command, request):
        result = self.decode(command(self.handle, json.dumps(request).encode()))
        assert "transfer" in result, result

    def wait(self, kind):
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            for event in self.decode(self.PollEvents(self.handle, 64)):
                if event["type"] == kind:
                    return event.get("payload")
                if event["type"] in {"transfer.failed", "transfer.cancelled"}:
                    raise RuntimeError(event.get("error", event["type"]))
            time.sleep(0.02)
        raise TimeoutError(kind)


def free_ports():
    with socket.socket() as control, socket.socket() as data:
        for listener in (control, data):
            listener.bind(("127.0.0.1", 0))
        return control.getsockname()[1], data.getsockname()[1]


def wait_for_port(port, relay):
    for _ in range(100):
        if relay.poll() is not None:
            raise RuntimeError("relay exited before listening")
        try:
            with socket.create_connection(("127.0.0.1", port), timeout=0.1):
                return
        except OSError:
            time.sleep(0.02)
    raise TimeoutError("relay did not listen")


def check(cli, library, root):
    control, data = free_ports()
    address = f"127.0.0.1:{control}"
    flags = [
        cli, "--no-update-check", "--disable-clipboard", "--yes",
        "--relay", address, "--relay6", "", "--pass", "smoke-pass",
    ]
    env = dict(os.environ, HOME=str(root), XDG_CONFIG_HOME=str(root / "config"))
    env.pop("CROC_SECRET", None)
    relay_command = [*flags, "relay", "--host", "127.0.0.1", "--ports", f"{control},{data}"]
    with subprocess.Popen(relay_command, env=env, stdout=subprocess.DEVNULL,
                          stderr=subprocess.DEVNULL) as relay:
        bridge = Bridge(library)
        try:
            wait_for_port(control, relay)
            settings = {"address": address, "password": "smoke-pass", "relay_only": True}
            source = root / "compat.txt"
            source.write_text("engine <-> croc CLI\n", encoding="utf-8")
            bridge.start(bridge.SendByCode, {"paths": [str(source)], "relay": settings})
            code = bridge.wait("transfer.code_ready")["code_phrase"]
            cli_destination = root / "cli-download"
            cli_destination.mkdir()
            subprocess.run(
                [*flags, "--out", str(cli_destination)],
                env=dict(env, CROC_SECRET=code),
                check=True, timeout=15, capture_output=True,
            )
            bridge.wait("transfer.completed")
            assert (cli_destination / source.name).read_bytes() == source.read_bytes()
            print("C ABI sender -> upstream CLI receiver passed", flush=True)

            engine_destination = root / "engine-download"
            code = "test-croc-integration"
            with subprocess.Popen(
                [*flags, "send", "--transport", "relay", str(source)],
                env=dict(env, CROC_SECRET=code),
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            ) as sender:
                try:
                    bridge.start(bridge.ReceiveByCode, {
                        "code": code, "directory": str(engine_destination), "relay": settings,
                    })
                    consent = bridge.wait("transfer.consent_requested")
                    assert bridge.ReplyConsent(bridge.handle, consent["request_id"].encode(), 1)
                    bridge.wait("transfer.completed")
                    assert sender.wait(timeout=15) == 0
                    assert (engine_destination / source.name).read_bytes() == source.read_bytes()
                    print("upstream CLI sender -> C ABI receiver passed", flush=True)
                finally:
                    if sender.poll() is None:
                        sender.terminate()
        finally:
            bridge.Destroy(bridge.handle)
            if relay.poll() is None:
                relay.terminate()


if __name__ == "__main__":
    if len(sys.argv) != 3:
        raise SystemExit("Usage: code_compat_linux.py /path/to/croc /path/to/libcroc_engine.so")
    with tempfile.TemporaryDirectory(prefix="croc-code-compat-") as work:
        check(*sys.argv[1:], Path(work))
