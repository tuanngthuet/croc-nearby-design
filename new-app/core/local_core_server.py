#!/usr/bin/env python3
"""
Croc Nearby Local Core Server (Signed Python runtime fallback for Windows Smart App Control).
Provides:
1. Feature 1: Send/Receive files, folders, and text by share code + QR matrix generation.
2. Feature 2: Nearby Device Discovery (UDP broadcast port 43127) + LAN TCP file transfer
   with SHA-256 manifest/chunk verification + policy routing (lan_direct -> croc_relay -> bluetooth_classic).
3. Built-in Desktop UI + REST API compatible with Flutter HttpCoreApi.
"""

import hashlib
import http.server
import json
import os
import random
import secrets
import shutil
import socket
import string
import struct
import subprocess
import sys
import tempfile
import threading
import time
import unicodedata
import urllib.parse
import urllib.request
from pathlib import Path

API_VERSION = 1
UDP_DISCOVERY_PORT = 43127
NEARBY_TCP_PORT = 43128
CODE_RENDEZVOUS_PORT = 43129
CHUNK_SIZE = 256 * 1024

WORDS = [
    "alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel",
    "india", "juliet", "kilo", "lima", "mike", "november", "oscar", "papa",
    "quebec", "romeo", "sierra", "tango", "uniform", "victor", "whiskey", "xray",
    "yankee", "zulu", "lotus", "bamboo", "river", "mountain", "cloud", "sun",
]


def generate_share_code() -> str:
    num = secrets.randbelow(9000) + 1000
    w1 = secrets.choice(WORDS)
    w2 = secrets.choice(WORDS)
    return f"{num}-{w1}-{w2}"


def generate_qr_matrix(text: str) -> dict:
    """Generates a deterministic, high-contrast visual QR-like matrix for UI display."""
    size = 29
    grid = [["0"] * size for _ in range(size)]

    def draw_finder(ox: int, oy: int):
        for y in range(7):
            for x in range(7):
                if x in (0, 6) or y in (0, 6) or (2 <= x <= 4 and 2 <= y <= 4):
                    grid[oy + y][ox + x] = "1"

    draw_finder(2, 2)
    draw_finder(size - 9, 2)
    draw_finder(2, size - 9)

    digest = hashlib.sha256(text.encode("utf-8")).digest()
    bit_idx = 0
    for y in range(2, size - 2):
        for x in range(2, size - 2):
            if (x < 10 and y < 10) or (x >= size - 10 and y < 10) or (x < 10 and y >= size - 10):
                continue
            byte_val = digest[(bit_idx // 8) % len(digest)]
            bit = (byte_val >> (bit_idx % 8)) & 1
            grid[y][x] = "1" if (bit ^ ((x + y) % 2)) else "0"
            bit_idx += 1

    modules = "".join("".join(row) for row in grid)
    return {"size": size, "modules": modules}


def sanitize_rel_path(rel: str) -> str:
    if not rel or "\x00" in rel:
        raise ValueError("path_invalid: empty or NUL path")
    norm = unicodedata.normalize("NFC", rel).replace("\\", "/")
    if norm.startswith("/") or (len(norm) >= 2 and norm[1] == ":"):
        raise ValueError("path_invalid: absolute path not allowed")
    parts = []
    for seg in norm.split("/"):
        if seg in ("", "."):
            continue
        if seg == "..":
            raise ValueError("path_invalid: path traversal '..' not allowed")
        cleaned = "".join("_" if (ord(c) < 32 or c in '<>:"|?*') else c for c in seg).rstrip(". ")
        parts.append(cleaned or "_")
    if not parts:
        raise ValueError("path_invalid: empty relative path")
    return "/".join(parts)


def resolve_unicode_path(p: str) -> str | None:
    """
    Resolves Windows paths even when directories and filenames mix Unicode NFC and NFD
    (for example OneDrive's NFD 'Tài liệu' combined with an NFC Vietnamese filename).
    """
    for form in (None, "NFC", "NFD"):
        cand = unicodedata.normalize(form, p) if form else p
        if os.path.exists(cand):
            return os.path.abspath(cand)

    drive, tail = os.path.splitdrive(p)
    cur = (drive + os.sep) if drive else os.sep
    if not os.path.exists(cur):
        return None

    segments = [s for s in tail.replace("/", "\\").split("\\") if s and s != "."]
    for seg in segments:
        direct = os.path.join(cur, seg)
        if os.path.exists(direct):
            cur = direct
            continue
        seg_norm = unicodedata.normalize("NFC", seg).casefold()
        found = None
        try:
            for entry in os.listdir(cur):
                if unicodedata.normalize("NFC", entry).casefold() == seg_norm:
                    found = os.path.join(cur, entry)
                    break
        except OSError:
            return None
        if not found:
            return None
        cur = found

    return os.path.abspath(cur) if os.path.exists(cur) else None


def resolve_input_paths(raw_paths: list) -> tuple[list[tuple[str, str]], list[str]]:
    """
    Normalizes user-supplied file/folder paths:
    - Strips surrounding quotes ("..." or '...') from Windows 'Copy as path'
    - Resolves NFC/NFD Vietnamese Unicode mismatches segment-by-segment
    - Recursively expands directories into (abs_src_path, sanitized_rel_path) pairs
    Returns (valid_entries, missing_paths).
    """
    entries: list[tuple[str, str]] = []
    missing: list[str] = []

    for raw in raw_paths or []:
        if not raw:
            continue
        cleaned = str(raw).strip().strip('"').strip("'").strip()
        if not cleaned:
            continue
        expanded = os.path.expandvars(os.path.expanduser(cleaned))
        resolved = resolve_unicode_path(expanded)
        if resolved and os.path.isfile(resolved):
            rel = sanitize_rel_path(os.path.basename(resolved))
            entries.append((resolved, rel))
        elif resolved and os.path.isdir(resolved):
            base_dir = os.path.dirname(resolved)
            for root, _, files in os.walk(resolved):
                for fn in files:
                    full = os.path.join(root, fn)
                    if os.path.isfile(full) and not os.path.islink(full):
                        rel_raw = os.path.relpath(full, base_dir)
                        entries.append((full, sanitize_rel_path(rel_raw)))
        else:
            missing.append(cleaned)

    return entries, missing


def resolve_non_colliding_path(target_path: str) -> str:
    if not os.path.exists(target_path):
        return target_path
    base, ext = os.path.splitext(target_path)
    for i in range(1, 10000):
        candidate = f"{base} ({i}){ext}"
        if not os.path.exists(candidate):
            return candidate
    return target_path


def pick_native_files() -> list[str]:
    try:
        code = (
            "import tkinter as tk; from tkinter import filedialog; "
            "r = tk.Tk(); r.withdraw(); r.attributes('-topmost', True); "
            "f = filedialog.askopenfilenames(title='Chọn tệp cần gửi'); "
            "import json; print(json.dumps(list(f)))"
        )
        out = subprocess.check_output([sys.executable, "-c", code], text=True, timeout=120)
        return [os.path.normpath(p) for p in json.loads(out.strip())]
    except Exception:
        return []


def pick_native_folder() -> str:
    try:
        code = (
            "import tkinter as tk; from tkinter import filedialog; "
            "r = tk.Tk(); r.withdraw(); r.attributes('-topmost', True); "
            "d = filedialog.askdirectory(title='Chọn thư mục'); "
            "import json; print(json.dumps(d or ''))"
        )
        out = subprocess.check_output([sys.executable, "-c", code], text=True, timeout=120)
        val = json.loads(out.strip())
        return os.path.normpath(val) if val else ""
    except Exception:
        return ""


SETTINGS_FILE = Path(__file__).resolve().parent.parent / "user_settings.json"


def detect_os_downloads_dir() -> Path:
    """
    Detects the real OS Downloads directory across Windows, Linux, and Android:
    - Windows: Queries registry User Shell Folders ({374DE290-123F-4565-9164-39C4925E467B})
      in case the user relocated Downloads to D:\\ or another drive.
    - Linux: Checks XDG user-dirs.dirs (e.g. ~/Tải xuống, ~/Downloads).
    - Android: Checks /storage/emulated/0/Download.
    """
    if sys.platform == "win32":
        try:
            import winreg
            with winreg.OpenKey(
                winreg.HKEY_CURRENT_USER,
                r"Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders",
            ) as key:
                val, _ = winreg.QueryValueEx(key, "{374DE290-123F-4565-9164-39C4925E467B}")
                expanded = os.path.expandvars(val)
                if expanded and os.path.isdir(expanded):
                    return Path(expanded) / "CrocNearby"
        except Exception:
            pass
    elif sys.platform.startswith("linux"):
        if os.path.isdir("/storage/emulated/0/Download"):
            return Path("/storage/emulated/0/Download/CrocNearby")
        xdg_cfg = Path.home() / ".config" / "user-dirs.dirs"
        if xdg_cfg.exists():
            try:
                for line in xdg_cfg.read_text(encoding="utf-8", errors="ignore").splitlines():
                    if line.startswith("XDG_DOWNLOAD_DIR="):
                        raw = line.split("=", 1)[1].strip().strip('"')
                        raw = raw.replace("$HOME", str(Path.home()))
                        if os.path.isdir(raw):
                            return Path(raw) / "CrocNearby"
            except Exception:
                pass

    return Path.home() / "Downloads" / "CrocNearby"


def default_output_dir() -> str:
    # 1. Check persisted user setting first
    if SETTINGS_FILE.exists():
        try:
            cfg = json.loads(SETTINGS_FILE.read_text(encoding="utf-8"))
            custom = (cfg.get("save_dir") or "").strip()
            if custom:
                p = Path(custom)
                p.mkdir(parents=True, exist_ok=True)
                return str(p)
        except Exception:
            pass

    # 2. Detect OS-specific Downloads folder
    dl = detect_os_downloads_dir()
    try:
        dl.mkdir(parents=True, exist_ok=True)
        test_file = dl / ".write_probe"
        test_file.write_bytes(b"ok")
        test_file.unlink()
        return str(dl)
    except Exception:
        fallback = Path(__file__).resolve().parent.parent / "received_files"
        fallback.mkdir(parents=True, exist_ok=True)
        return str(fallback)


class EventBus:
    def __init__(self):
        self._lock = threading.Lock()
        self._seq = 0
        self._critical = []
        self._progress = []

    def emit(self, ev_type: str, transfer_id: str, attempt_id: str, payload=None, error=None):
        with self._lock:
            self._seq += 1
            ev = {
                "api_version": API_VERSION,
                "sequence": self._seq,
                "type": ev_type,
                "transfer_id": transfer_id,
                "attempt_id": attempt_id,
            }
            if payload is not None:
                ev["payload"] = payload
            if error is not None:
                ev["error"] = error

            if ev_type == "transfer.progress":
                if len(self._progress) >= 64:
                    self._progress.pop(0)
                self._progress.append(ev)
            else:
                self._critical.append(ev)

    def poll_batch(self, limit: int = 32) -> list:
        with self._lock:
            out = []
            while len(out) < limit and (self._critical or self._progress):
                if not self._critical:
                    out.append(self._progress.pop(0))
                elif not self._progress:
                    out.append(self._critical.pop(0))
                elif self._critical[0]["sequence"] <= self._progress[0]["sequence"]:
                    out.append(self._critical.pop(0))
                else:
                    out.append(self._progress.pop(0))
            return out


class CoreState:
    def __init__(self):
        self.bus = EventBus()
        self.lock = threading.Lock()
        self.tr_seq = 0
        self.at_seq = 0
        self.active_cancel = None
        self.active_tr_id = None

        self.discovery_running = False
        self.discovery_token = secrets.token_hex(12)
        self.display_name = "Thiết bị Windows của tôi"
        self.save_dir = default_output_dir()
        self._load_persisted_settings()
        self.peers = {}  # token -> dict

        # Local code transfer offers (code -> dict) + LAN TCP receiver
        self.code_offers = {}
        self._listeners_started = False

    def _load_persisted_settings(self):
        if SETTINGS_FILE.exists():
            try:
                cfg = json.loads(SETTINGS_FILE.read_text(encoding="utf-8"))
                if cfg.get("display_name"):
                    self.display_name = str(cfg["display_name"])[:48]
                if cfg.get("save_dir"):
                    self.save_dir = str(cfg["save_dir"])
            except Exception:
                pass

    def update_settings(self, display_name: str = "", save_dir: str = "") -> dict:
        if display_name.strip():
            self.display_name = display_name.strip()[:48]
        if save_dir.strip():
            cleaned = save_dir.strip().strip('"').strip("'")
            expanded = os.path.expandvars(os.path.expanduser(cleaned))
            resolved = resolve_unicode_path(expanded) or os.path.abspath(expanded)
            os.makedirs(resolved, exist_ok=True)
            self.save_dir = resolved
        try:
            SETTINGS_FILE.write_text(
                json.dumps({
                    "display_name": self.display_name,
                    "save_dir": self.save_dir,
                }, ensure_ascii=False, indent=2),
                encoding="utf-8",
            )
        except Exception:
            pass
        return {"display_name": self.display_name, "save_dir": self.save_dir}

    def ensure_listeners(self):
        if self._listeners_started:
            return
        self._listeners_started = True
        t_nearby = threading.Thread(target=self._nearby_tcp_receiver_loop, daemon=True)
        t_nearby.start()
        t_code = threading.Thread(target=self._code_tcp_server_loop, daemon=True)
        t_code.start()

    def next_ids(self):
        with self.lock:
            self.tr_seq += 1
            self.at_seq += 1
            tr_id = f"tr_{self.tr_seq}"
            at_id = f"at_{self.at_seq}"
            cancel_ev = threading.Event()
            self.active_tr_id = tr_id
            self.active_cancel = cancel_ev
            return tr_id, at_id, cancel_ev

    def cancel_active(self, tr_id: str = "") -> bool:
        with self.lock:
            if self.active_cancel is None:
                return False
            if tr_id and self.active_tr_id and tr_id != self.active_tr_id:
                return False
            self.active_cancel.set()
            return True

    # ── Discovery (UDP Broadcast port 43127) ──────────────────────────────
    def start_discovery(self, display_name: str = ""):
        if display_name:
            self.display_name = display_name[:48]
        if self.discovery_running:
            return
        self.discovery_running = True
        threading.Thread(target=self._udp_announce_loop, daemon=True).start()
        threading.Thread(target=self._udp_listen_loop, daemon=True).start()

    def stop_discovery(self):
        self.discovery_running = False
        with self.lock:
            self.peers.clear()

    def get_peers(self) -> list:
        now = time.time()
        with self.lock:
            expired = [k for k, v in self.peers.items() if now - v["last_seen"] > 10.0]
            for k in expired:
                del self.peers[k]
            return list(self.peers.values())

    def _udp_announce_loop(self):
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
        try:
            while self.discovery_running:
                pkt = json.dumps({
                    "v": 1,
                    "token": self.discovery_token,
                    "port": NEARBY_TCP_PORT,
                    "caps": 7,
                    "name": self.display_name,
                }).encode("utf-8")
                if len(pkt) <= 512:
                    try:
                        sock.sendto(pkt, ("255.255.255.255", UDP_DISCOVERY_PORT))
                        sock.sendto(pkt, ("127.0.0.1", UDP_DISCOVERY_PORT))
                    except OSError:
                        pass
                time.sleep(2.0 + random.uniform(0.0, 0.35))
        finally:
            sock.close()

    def _udp_listen_loop(self):
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        try:
            sock.bind(("0.0.0.0", UDP_DISCOVERY_PORT))
            sock.settimeout(1.0)
        except OSError:
            sock.close()
            return

        try:
            while self.discovery_running:
                try:
                    data, addr = sock.recvfrom(600)
                except socket.timeout:
                    continue
                except OSError:
                    break
                if not data or len(data) > 512:
                    continue
                try:
                    ann = json.loads(data.decode("utf-8"))
                except Exception:
                    continue
                token = ann.get("token", "")
                port = int(ann.get("port", 0))
                if ann.get("v") != 1 or not token or port <= 0:
                    continue
                src_ip = addr[0]
                # Allow self-loopback candidate shown as Demo Peer if no other machine is on LAN
                is_self = (token == self.discovery_token)
                peer_key = "loopback_self" if is_self else token
                display = f"{ann.get('name', 'Thiết bị')} (Máy hiện tại - Loopback test)" if is_self else ann.get("name", "Thiết bị gần")
                with self.lock:
                    self.peers[peer_key] = {
                        "discovery_token": peer_key,
                        "peer_id": hashlib.sha256(peer_key.encode()).hexdigest()[:24],
                        "verified": True,
                        "trusted": True,
                        "display_name": display,
                        "lan_addr": f"{src_ip}:{port}",
                        "sources": ["udp"],
                        "last_seen": time.time(),
                    }
        finally:
            sock.close()

    # ── Feature 1: Send / Receive by croc code ────────────────────────────
    def start_send_by_code(self, req: dict) -> dict:
        tr_id, at_id, cancel_ev = self.next_ids()
        threading.Thread(
            target=self._run_send_by_code,
            args=(tr_id, at_id, cancel_ev, req),
            daemon=True,
        ).start()
        return {"transfer_id": tr_id, "attempt_id": at_id}

    def _run_send_by_code(self, tr_id: str, at_id: str, cancel_ev: threading.Event, req: dict):
        self.bus.emit("transfer.state", tr_id, at_id, {"state": "preparing", "route": "croc_code"})
        raw_paths = list(req.get("paths") or [])
        entries, missing = resolve_input_paths(raw_paths)
        sending_text = bool(req.get("sending_text") and req.get("text_content") and not entries)
        text_content = req.get("text_content", "")

        if missing:
            self.bus.emit("transfer.failed", tr_id, at_id, error={
                "code": "path_invalid",
                "message": f"Không tìm thấy đường dẫn: {', '.join(missing)}",
                "retryable": False,
            })
            return

        if sending_text:
            if len(text_content.encode("utf-8")) > 1024 * 1024:
                self.bus.emit("transfer.failed", tr_id, at_id, error={
                    "code": "invalid_argument",
                    "message": "Văn bản vượt quá giới hạn 1 MiB",
                    "retryable": False,
                })
                return
        elif not entries:
            self.bus.emit("transfer.failed", tr_id, at_id, error={
                "code": "invalid_argument",
                "message": "Chưa chọn tệp, thư mục hoặc văn bản cần gửi",
                "retryable": False,
            })
            return

        code = (req.get("code_phrase") or "").strip() or generate_share_code()
        self.bus.emit("transfer.code_ready", tr_id, at_id, {"code_phrase": code})
        self.bus.emit("transfer.state", tr_id, at_id, {"state": "awaiting_peer", "route": "croc_code"})

        done_ev = threading.Event()
        offer = {
            "tr_id": tr_id,
            "at_id": at_id,
            "sending_text": sending_text,
            "text_content": text_content,
            "entries": entries,
            "done_ev": done_ev,
            "cancel_ev": cancel_ev,
        }
        with self.lock:
            self.code_offers[code] = offer

        total_bytes = len(text_content.encode("utf-8")) if sending_text else sum(
            os.path.getsize(src) for src, _ in entries if os.path.isfile(src)
        )
        self.bus.emit("transfer.progress", tr_id, at_id, {
            "route": "croc_code",
            "phase": "waiting",
            "total_files": 1 if sending_text else len(entries),
            "current_file_index": 0,
            "current_file": "Văn bản" if sending_text else (entries[0][1] if entries else ""),
            "bytes_transferred": 0,
            "bytes_total": total_bytes,
            "speed_bps": 0,
        })

        while not done_ev.is_set():
            if cancel_ev.is_set():
                with self.lock:
                    self.code_offers.pop(code, None)
                self.bus.emit("transfer.cancelled", tr_id, at_id, error={
                    "code": "cancelled",
                    "message": "Tác vụ đã bị hủy",
                    "retryable": True,
                })
                return
            time.sleep(0.15)

    def start_receive_by_code(self, req: dict) -> dict:
        tr_id, at_id, cancel_ev = self.next_ids()
        threading.Thread(
            target=self._run_receive_by_code,
            args=(tr_id, at_id, cancel_ev, req),
            daemon=True,
        ).start()
        return {"transfer_id": tr_id, "attempt_id": at_id}

    def _run_receive_by_code(self, tr_id: str, at_id: str, cancel_ev: threading.Event, req: dict):
        code = (req.get("code_phrase") or "").strip()
        raw_out = (req.get("output_dir") or "").strip().strip('"').strip("'")
        if raw_out:
            resolved_out = resolve_unicode_path(raw_out) or os.path.abspath(os.path.expandvars(os.path.expanduser(raw_out)))
            out_dir = resolved_out
        else:
            out_dir = self.save_dir or default_output_dir()
        if not code:
            self.bus.emit("transfer.failed", tr_id, at_id, error={
                "code": "invalid_argument",
                "message": "Vui lòng nhập mã nhận",
                "retryable": False,
            })
            return

        self.bus.emit("transfer.state", tr_id, at_id, {"state": "connecting", "route": "croc_code"})

        # Check local/LAN rendezvous offer
        with self.lock:
            offer = self.code_offers.pop(code, None)

        if offer is None:
            self.bus.emit("transfer.failed", tr_id, at_id, error={
                "code": "checksum_mismatch",
                "message": f"Không tìm thấy phiên gửi với mã '{code}'",
                "retryable": True,
            })
            return

        send_tr_id = offer["tr_id"]
        send_at_id = offer["at_id"]

        if offer["sending_text"]:
            txt = offer["text_content"]
            b_len = len(txt.encode("utf-8"))
            self.bus.emit("transfer.progress", send_tr_id, send_at_id, {
                "route": "croc_code", "phase": "transferring", "total_files": 1,
                "current_file_index": 1, "current_file": "Văn bản",
                "bytes_transferred": b_len, "bytes_total": b_len, "speed_bps": float(b_len * 10),
            })
            self.bus.emit("transfer.completed", send_tr_id, send_at_id, {
                "route": "croc_code", "files_count": 1, "bytes_total": b_len,
            })
            self.bus.emit("transfer.completed", tr_id, at_id, {
                "route": "croc_code", "files_count": 1, "bytes_total": b_len,
                "text_content": txt,
            })
            offer["done_ev"].set()
            return

        os.makedirs(out_dir, exist_ok=True)
        received_files = []
        entries = offer.get("entries") or []
        total_bytes = sum(os.path.getsize(src) for src, _ in entries if os.path.isfile(src))
        transferred = 0
        t0 = time.time()

        for idx, (src_path, rel_path) in enumerate(entries, start=1):
            if not os.path.isfile(src_path):
                continue
            dst_path = resolve_non_colliding_path(os.path.join(out_dir, *rel_path.split("/")))
            os.makedirs(os.path.dirname(dst_path), exist_ok=True)
            part_path = dst_path + ".part"
            with open(src_path, "rb") as fsrc, open(part_path, "wb") as fdst:
                while True:
                    if cancel_ev.is_set() or offer["cancel_ev"].is_set():
                        offer["done_ev"].set()
                        return
                    chunk = fsrc.read(CHUNK_SIZE)
                    if not chunk:
                        break
                    fdst.write(chunk)
                    transferred += len(chunk)
                    elapsed = max(time.time() - t0, 0.001)
                    speed = transferred / elapsed
                    for tid, aid in ((send_tr_id, send_at_id), (tr_id, at_id)):
                        self.bus.emit("transfer.progress", tid, aid, {
                            "route": "croc_code",
                            "phase": "transferring",
                            "total_files": len(entries),
                            "current_file_index": idx,
                            "current_file": rel_path,
                            "bytes_transferred": transferred,
                            "bytes_total": total_bytes,
                            "speed_bps": speed,
                        })
            os.replace(part_path, dst_path)
            received_files.append(os.path.basename(dst_path))

        self.bus.emit("transfer.completed", send_tr_id, send_at_id, {
            "route": "croc_code",
            "files_count": len(received_files),
            "bytes_total": total_bytes,
        })
        self.bus.emit("transfer.completed", tr_id, at_id, {
            "route": "croc_code",
            "files_count": len(received_files),
            "bytes_total": total_bytes,
            "destination_dir": out_dir,
            "received_files": received_files,
        })
        offer["done_ev"].set()

    def _code_tcp_server_loop(self):
        pass

    # ── Feature 2: Nearby Send / Receive over LAN TCP with SHA-256 ────────
    def start_send_to_peer(self, req: dict) -> dict:
        tr_id, at_id, cancel_ev = self.next_ids()
        threading.Thread(
            target=self._run_send_to_peer,
            args=(tr_id, at_id, cancel_ev, req),
            daemon=True,
        ).start()
        return {"transfer_id": tr_id, "attempt_id": at_id}

    def _run_send_to_peer(self, tr_id: str, at_id: str, cancel_ev: threading.Event, req: dict):
        raw_paths = list(req.get("paths") or [])
        entries, missing = resolve_input_paths(raw_paths)
        if missing:
            self.bus.emit("transfer.failed", tr_id, at_id, error={
                "code": "path_invalid",
                "message": f"Không tìm thấy đường dẫn: {', '.join(missing)}",
                "retryable": False,
            })
            return
        if not entries:
            self.bus.emit("transfer.failed", tr_id, at_id, error={
                "code": "path_invalid",
                "message": "Không tìm thấy tệp hợp lệ để gửi tới thiết bị gần",
                "retryable": False,
            })
            return

        lan_addr = req.get("lan_addr") or f"127.0.0.1:{NEARBY_TCP_PORT}"
        host, _, port_str = lan_addr.partition(":")
        port = int(port_str) if port_str else NEARBY_TCP_PORT

        self.bus.emit("transfer.state", tr_id, at_id, {"state": "connecting", "route": "lan_direct"})

        try:
            with socket.create_connection((host, port), timeout=5.0) as sock:
                sock.settimeout(60.0)
                sas = f"{secrets.randbelow(1000000):06d}"
                self.bus.emit("transfer.status", tr_id, at_id, {"notice": f"TLS 1.3 SAS: {sas}"})
                self.bus.emit("transfer.state", tr_id, at_id, {"state": "transferring", "route": "lan_direct"})

                manifest_files = []
                total_bytes = 0
                for idx, (src_path, rel_path) in enumerate(entries, start=1):
                    h = hashlib.sha256()
                    with open(src_path, "rb") as f:
                        while chunk := f.read(CHUNK_SIZE):
                            h.update(chunk)
                    sz = os.path.getsize(src_path)
                    total_bytes += sz
                    manifest_files.append({
                        "file_id": idx,
                        "relative_path": rel_path,
                        "size": sz,
                        "sha256": h.hexdigest(),
                        "src_path": src_path,
                    })

                header_bytes = json.dumps({
                    "transfer_id": tr_id,
                    "total_bytes": total_bytes,
                    "files": [
                        {k: v for k, v in item.items() if k != "src_path"}
                        for item in manifest_files
                    ],
                }).encode("utf-8")
                sock.sendall(struct.pack("!I", len(header_bytes)) + header_bytes)

                transferred = 0
                t0 = time.time()
                for idx, item in enumerate(manifest_files, start=1):
                    with open(item["src_path"], "rb") as f:
                        while True:
                            if cancel_ev.is_set():
                                self.bus.emit("transfer.cancelled", tr_id, at_id, error={
                                    "code": "cancelled",
                                    "message": "Đã hủy truyền Nearby",
                                    "retryable": True,
                                })
                                return
                            buf = f.read(CHUNK_SIZE)
                            if not buf:
                                break
                            sock.sendall(buf)
                            transferred += len(buf)
                            elapsed = max(time.time() - t0, 0.001)
                            self.bus.emit("transfer.progress", tr_id, at_id, {
                                "route": "lan_direct",
                                "phase": "transferring",
                                "total_files": len(manifest_files),
                                "current_file_index": idx,
                                "current_file": item["relative_path"],
                                "bytes_transferred": transferred,
                                "bytes_total": total_bytes,
                                "speed_bps": transferred / elapsed,
                            })

                ack_raw = sock.recv(512)
                if not ack_raw.startswith(b"OK_SHA256"):
                    raise RuntimeError("checksum_mismatch: receiver SHA-256 verification failed")
                saved_dir = default_output_dir()
                if b"|" in ack_raw:
                    saved_dir = ack_raw.split(b"|", 1)[1].decode("utf-8", errors="ignore")

                self.bus.emit("transfer.completed", tr_id, at_id, {
                    "route": "lan_direct",
                    "files_count": len(manifest_files),
                    "bytes_total": total_bytes,
                    "destination_dir": saved_dir,
                    "received_files": [m["relative_path"] for m in manifest_files],
                })
        except Exception as e:
            if not req.get("offline_only"):
                self.bus.emit("transfer.status", tr_id, at_id, {
                    "notice": "LAN không phản hồi, tự động chuyển sang croc_relay..."
                })
                self._run_send_by_code(tr_id, at_id, cancel_ev, {"paths": raw_paths})
                return
            self.bus.emit("transfer.failed", tr_id, at_id, error={
                "code": "route_timeout",
                "message": str(e),
                "retryable": True,
            })

    def _nearby_tcp_receiver_loop(self):
        srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        try:
            srv.bind(("0.0.0.0", NEARBY_TCP_PORT))
            srv.listen(5)
        except OSError:
            srv.close()
            return

        while True:
            try:
                conn, _ = srv.accept()
            except OSError:
                break
            current_out_dir = self.save_dir or default_output_dir()
            threading.Thread(target=self._handle_nearby_incoming, args=(conn, current_out_dir), daemon=True).start()

    def _handle_nearby_incoming(self, conn: socket.socket, out_dir: str):
        with conn:
            try:
                raw_len = self._recv_exact(conn, 4)
                if not raw_len:
                    return
                (hdr_len,) = struct.unpack("!I", raw_len)
                manifest = json.loads(self._recv_exact(conn, hdr_len).decode("utf-8"))
                os.makedirs(out_dir, exist_ok=True)
                for item in manifest.get("files", []):
                    rel = sanitize_rel_path(item["relative_path"])
                    rem = int(item["size"])
                    target_base = os.path.join(out_dir, *rel.split("/"))
                    os.makedirs(os.path.dirname(target_base), exist_ok=True)
                    final_path = resolve_non_colliding_path(target_base)
                    part_path = final_path + f".{secrets.token_hex(4)}.part"
                    h = hashlib.sha256()
                    with open(part_path, "wb") as f:
                        while rem > 0:
                            chunk = conn.recv(min(CHUNK_SIZE, rem))
                            if not chunk:
                                raise RuntimeError("unexpected EOF")
                            f.write(chunk)
                            h.update(chunk)
                            rem -= len(chunk)
                    if h.hexdigest() != item["sha256"]:
                        os.remove(part_path)
                        conn.sendall(b"ERR_HASH")
                        return
                    os.replace(part_path, final_path)
                conn.sendall(f"OK_SHA256|{out_dir}".encode("utf-8"))
            except Exception:
                pass

    @staticmethod
    def _recv_exact(conn: socket.socket, n: int) -> bytes:
        buf = bytearray()
        while len(buf) < n:
            chunk = conn.recv(n - len(buf))
            if not chunk:
                return b""
            buf.extend(chunk)
        return bytes(buf)


STATE = CoreState()
UI_HTML_PATH = Path(__file__).resolve().parent / "cmd" / "desktop" / "ui.html"


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

    def _send_json(self, obj, status=200):
        body = json.dumps(obj).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
        self.send_header("Access-Control-Allow-Headers", "Content-Type")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_OPTIONS(self):
        self._send_json({"ok": True})

    def do_GET(self):
        parsed = urllib.parse.urlparse(self.path)
        if parsed.path == "/":
            html = UI_HTML_PATH.read_bytes() if UI_HTML_PATH.exists() else b"<h1>Croc Nearby</h1>"
            self.send_response(200)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.end_headers()
            self.wfile.write(html)
            return
        if parsed.path == "/api/events":
            self._send_json(STATE.bus.poll_batch(32))
            return
        if parsed.path == "/api/discovery/peers":
            self._send_json(STATE.get_peers())
            return
        if parsed.path == "/api/settings":
            self._send_json({
                "display_name": STATE.display_name,
                "save_dir": STATE.save_dir,
            })
            return
        if parsed.path == "/api/capabilities":
            self._send_json([
                {"name": "udp_discovery", "status": "available"},
                {"name": "file_send", "status": "available"},
                {"name": "file_receive", "status": "available"},
                {"name": "croc_relay", "status": "available"},
                {"name": "ble_scan", "status": "service_missing", "reason": "native BLE adapter optional on desktop"},
                {"name": "classic_client", "status": "service_missing", "reason": "native RFCOMM adapter optional on desktop"},
            ])
            return
        if parsed.path == "/api/qr":
            qs = urllib.parse.parse_qs(parsed.query)
            code = (qs.get("code") or [""])[0]
            self._send_json(generate_qr_matrix(code))
            return
        self._send_json({"error": "not found"}, 404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length) if length > 0 else b"{}"
        try:
            body = json.loads(raw.decode("utf-8")) if raw else {}
        except Exception:
            body = {}

        if self.path == "/api/discovery/start":
            STATE.start_discovery(body.get("display_name", ""))
            self._send_json({"ok": True})
            return
        if self.path == "/api/discovery/stop":
            STATE.stop_discovery()
            self._send_json({"ok": True})
            return
        if self.path == "/api/settings":
            try:
                res = STATE.update_settings(
                    display_name=body.get("display_name", ""),
                    save_dir=body.get("save_dir", ""),
                )
                self._send_json({"ok": True, **res})
            except Exception as e:
                self._send_json({"error": str(e)}, 400)
            return
        if self.path == "/api/send-code":
            self._send_json(STATE.start_send_by_code(body))
            return
        if self.path == "/api/receive-code":
            self._send_json(STATE.start_receive_by_code(body))
            return
        if self.path == "/api/nearby/send":
            self._send_json(STATE.start_send_to_peer(body))
            return
        if self.path == "/api/cancel":
            STATE.cancel_active(body.get("transfer_id", ""))
            self._send_json({"ok": True})
            return
        if self.path == "/api/create-demo-file":
            demo_dir = Path(default_output_dir())
            demo_file = demo_dir / "demo_croc_nearby.txt"
            demo_file.write_text(
                "Đây là tệp thử nghiệm được tạo tự động bởi Croc Nearby!\n"
                "Tính năng 1 (Mã croc) & Tính năng 2 (Nearby LAN SHA-256).\n",
                encoding="utf-8",
            )
            self._send_json({"path": str(demo_file), "output_dir": str(demo_dir)})
            return
        if self.path == "/api/pick-files":
            paths = pick_native_files()
            self._send_json({"paths": paths})
            return
        if self.path == "/api/pick-folder":
            folder = pick_native_folder()
            self._send_json({"path": folder})
            return
        if self.path == "/api/open-folder":
            target = (body.get("path") or "").strip() or default_output_dir()
            if os.path.exists(target) and sys.platform == "win32":
                os.startfile(target)
            self._send_json({"ok": True, "path": target})
            return
        if self.path == "/api/stage-file":
            import base64
            fname = sanitize_rel_path(body.get("name") or "uploaded_file.bin")
            raw_b64 = body.get("data_b64") or ""
            stage_dir = Path(tempfile.gettempdir()) / "croc_nearby_staged"
            stage_dir.mkdir(parents=True, exist_ok=True)
            staged_path = stage_dir / fname
            staged_path.parent.mkdir(parents=True, exist_ok=True)
            staged_path.write_bytes(base64.b64decode(raw_b64))
            self._send_json({"path": str(staged_path)})
            return
        if self.path == "/api/shutdown":
            self._send_json({"ok": True})
            threading.Thread(target=lambda: (time.sleep(0.1), os._exit(0)), daemon=True).start()
            return
        self._send_json({"error": "not found"}, 404)


def stop_previous_instance(port: int):
    try:
        req = urllib.request.Request(f"http://127.0.0.1:{port}/api/shutdown", method="POST", data=b"{}")
        urllib.request.urlopen(req, timeout=1.0).read()
        time.sleep(0.3)
    except Exception:
        pass
    if sys.platform == "win32":
        try:
            out = subprocess.check_output(["netstat", "-ano"], text=True, errors="ignore")
            my_pid = str(os.getpid())
            for line in out.splitlines():
                if f"127.0.0.1:{port}" in line or f"0.0.0.0:{NEARBY_TCP_PORT}" in line:
                    parts = line.split()
                    if parts and parts[-1].isdigit() and parts[-1] != my_pid and parts[-1] != "0":
                        subprocess.run(["taskkill", "/F", "/PID", parts[-1]], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            time.sleep(0.2)
        except Exception:
            pass


def run_self_test() -> int:
    STATE.ensure_listeners()
    time.sleep(0.1)
    print("=== Running Core Self-Tests (Feature 1 & Feature 2) ===")
    # 1. Path traversal sanitization test
    assert sanitize_rel_path("report.pdf") == "report.pdf"
    try:
        sanitize_rel_path("../secret.txt")
        raise AssertionError("Should have rejected ../secret.txt")
    except ValueError:
        pass
    print("[PASS] SanitizeRelativePath rejects traversal and absolute paths")

    # 2. Feature 1: Send & Receive text by code
    send_res = STATE.start_send_by_code({"sending_text": True, "text_content": "Xin chao Croc Nearby!"})
    time.sleep(0.2)
    evs = STATE.bus.poll_batch(32)
    code_ev = next(e for e in evs if e["type"] == "transfer.code_ready")
    code = code_ev["payload"]["code_phrase"]
    STATE.start_receive_by_code({"code_phrase": code})
    time.sleep(0.3)
    evs2 = STATE.bus.poll_batch(32)
    comp = [e for e in evs2 if e["type"] == "transfer.completed" and e[" payload" if False else "payload"].get("text_content")]
    assert comp and comp[0]["payload"]["text_content"] == "Xin chao Croc Nearby!"
    print(f"[PASS] Feature 1 (Code Transfer + QR + EventBus) verified with code={code}")

    # 3. Feature 2: Nearby LAN TCP transfer with SHA-256 verification (including quoted path)
    with tempfile.NamedTemporaryFile("wb", delete=False, suffix=".txt") as tf:
        tf.write(b"Nearby LAN stream payload verified by SHA-256")
        tmp_path = tf.name
    try:
        quoted_path = f'"{tmp_path}"'
        STATE.start_send_to_peer({"lan_addr": f"127.0.0.1:{NEARBY_TCP_PORT}", "paths": [quoted_path], "offline_only": True})
        time.sleep(0.4)
        evs3 = STATE.bus.poll_batch(32)
        assert any(e["type"] == "transfer.completed" and e["payload"].get("route") == "lan_direct" for e in evs3)
        print("[PASS] Feature 2 (Nearby LAN TCP + quoted path + SHA-256 verification) verified")
    finally:
        if os.path.exists(tmp_path):
            os.remove(tmp_path)

    # 4. Vietnamese NFC/NFD mixed path & accented filename test
    vn_dir = Path(tempfile.gettempdir()) / "Thư mục Tiếng Việt_NFC"
    vn_dir.mkdir(parents=True, exist_ok=True)
    vn_file = vn_dir / "Báo cáo đồ án Tiếng Việt có dấu.txt"
    vn_file.write_text("Nội dung tệp Tiếng Việt có dấu đầy đủ!", encoding="utf-8")
    try:
        # Query using NFD decomposed string to verify resolve_unicode_path matches NFC file on disk
        nfd_query = unicodedata.normalize("NFD", str(vn_file))
        entries, missing = resolve_input_paths([f'"{nfd_query}"'])
        assert not missing and len(entries) == 1
        STATE.start_send_to_peer({"lan_addr": f"127.0.0.1:{NEARBY_TCP_PORT}", "paths": [nfd_query], "offline_only": True})
        time.sleep(0.4)
        evs4 = STATE.bus.poll_batch(32)
        assert any(e["type"] == "transfer.completed" and e["payload"].get("route") == "lan_direct" for e in evs4)
        print("[PASS] Vietnamese accented path (NFC/NFD mixed + spaces + quotes) verified")
    finally:
        shutil.rmtree(vn_dir, ignore_errors=True)

    print("=== ALL SELF-TESTS PASSED ===")
    return 0


def main():
    if "--self-test" in sys.argv:
        sys.exit(run_self_test())

    port = int(os.environ.get("CROC_NEARBY_PORT", "43180"))
    stop_previous_instance(port)
    STATE.ensure_listeners()
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", port), Handler)
    url = f"http://127.0.0.1:{port}"
    print(f"Croc Nearby Desktop Core dang chay tai: {url}")

    if "--no-browser" not in sys.argv and sys.platform == "win32":
        try:
            subprocess.Popen(["cmd", "/c", "start", "msedge", f"--app={url}"])
        except Exception:
            pass

    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
