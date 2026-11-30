"""Real Linux peer for integration_test/device_test.dart (isolated fixtures only)."""
import argparse
import ctypes
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import queue
import threading
import time

from code_compat_linux import Bridge


class Peer(Bridge):
    SIGNATURES = Bridge.SIGNATURES + [
        ('NearbyStart', [ctypes.c_uint64, ctypes.c_char_p], ctypes.c_void_p),
        ('NearbyPeers', [ctypes.c_uint64], ctypes.c_void_p),
        ('SendNearby', [ctypes.c_uint64, ctypes.c_char_p], ctypes.c_void_p),
        ('StartMedia', [ctypes.c_uint64, ctypes.c_char_p], ctypes.c_void_p),
        ('EnableMedia', [ctypes.c_uint64, ctypes.c_int], None),
        ('MediaStatus', [ctypes.c_uint64], ctypes.c_void_p),
        ('MediaStop', [ctypes.c_uint64], None),
        ('PushMedia', [ctypes.c_uint64, ctypes.c_void_p, ctypes.c_int, ctypes.c_uint64, ctypes.c_int], ctypes.c_int),
        ('ReadMedia', [ctypes.c_uint64, ctypes.c_void_p, ctypes.c_int, ctypes.POINTER(ctypes.c_uint64), ctypes.POINTER(ctypes.c_int)], ctypes.c_int),
    ]


def fixture(size):
    return bytes((i * 31 + 7) & 255 for i in range(256)) * (size // 256) + bytes((i * 31 + 7) & 255 for i in range(size % 256))


def run(args):
    root = args.root.resolve()
    root.mkdir(parents=True, exist_ok=True)
    os.environ['XDG_CONFIG_HOME'] = str(root / 'config')
    receiver = root / 'received'
    receiver.mkdir(exist_ok=True)
    source = root / 'desktop-fixture'
    (source / 'empty').mkdir(parents=True, exist_ok=True)
    (source / 'tệp.bin').write_bytes(fixture(2 * 1024 * 1024 + 31))
    (source / 'zero.bin').touch()
    bridge = Peer(str(args.library.resolve()))
    bridge.EnableMedia(bridge.handle, 1)
    status = bridge.decode(bridge.NearbyStart(bridge.handle, json.dumps({
        'name': 'Croc Test Linux', 'destination': str(receiver),
        'relay': {'local_only': True}, 'media': True,
    }).encode()))
    assert 'error' not in status, status
    commands = queue.Queue()
    state = {'sas': None, 'phone_sas': None, 'matched': False, 'terminal': None, 'media_frames': 0, 'errors': []}
    lock = threading.Lock()

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_POST(self):
            if self.headers.get('Authorization') != 'Bearer ' + args.secret:
                self.send_error(403)
                return
            length = int(self.headers.get('Content-Length', 0))
            if not 0 < length < 4096:
                self.send_error(400)
                return
            request = json.loads(self.rfile.read(length))
            if self.path == '/sas':
                with lock:
                    state['phone_sas'] = request['sas']
                    value = {'match': state['sas'] == request['sas']}
                    if value['match']:
                        state['matched'] = True
            elif self.path == '/command':
                commands.put(request)
                value = {'queued': True}
            elif self.path == '/check':
                data = (receiver / 'android-fixture' / 'tệp.bin').read_bytes()
                assert data == fixture(args.android_bytes)
                assert (receiver / 'android-fixture' / 'empty').is_dir()
                assert (receiver / 'android-fixture' / 'zero.bin').stat().st_size == 0
                value = {'sha256': hashlib.sha256(data).hexdigest()}
                print('PASS Android -> Linux LAN file/folder/Unicode/empty SHA256=' + value['sha256'], flush=True)
            elif self.path == '/state':
                with lock:
                    value = dict(state)
            else:
                self.send_error(404)
                return
            raw = json.dumps(value).encode()
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

    server = ThreadingHTTPServer((args.bind, args.port), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    print(f'READY http://{args.bind}:{args.port} root={root}', flush=True)
    pending_consent = None
    video = None
    video_index = 0
    next_frame = 0
    next_stats = 0
    received_video = (root / 'android-screen.h264').open('wb')
    buffer = ctypes.create_string_buffer(4 << 20)
    pts, flags = ctypes.c_uint64(), ctypes.c_int()
    try:
        while True:
            try:
                command = commands.get_nowait()
            except queue.Empty:
                command = None
            if command:
                action = command['action']
                if action == 'shutdown':
                    break
                if action == 'stop_media':
                    bridge.MediaStop(bridge.handle)
                else:
                    with lock:
                        state.update(sas=None, phone_sas=None, matched=False, terminal=None)
                    candidates = bridge.decode(bridge.NearbyPeers(bridge.handle))
                    peer = next((p for p in candidates if p['display_name'] == 'Croc Test Android'), None)
                    if peer is None:
                        deadline = command.setdefault('_deadline', time.monotonic() + 30)
                        if time.monotonic() >= deadline:
                            raise TimeoutError('Android discovery announcement did not arrive')
                        commands.put(command)
                        time.sleep(0.1)
                        continue
                    if action == 'media_send':
                        assert args.video, 'Provide an Annex B H264 test video'
                        stream = args.video.read_bytes()
                        chunks = stream.split(b'\x00\x00\x00\x01\x09')
                        video = [b'\x00\x00\x00\x01\x09' + chunk for chunk in chunks[1:]]
                        assert len(video) > 60, len(video)
                        video_index = 0
                        bridge.start(bridge.StartMedia, {'peer_token': peer['discovery_token']})
                    else:
                        bridge.start(bridge.SendNearby, {'peer_token': peer['discovery_token'], 'paths': [str(source)], 'relay': {'local_only': True}})
            for event in bridge.decode(bridge.PollEvents(bridge.handle, 64)):
                kind = event['type']
                if kind == 'transfer.consent_requested':
                    request = event['payload']
                    if request['kind'] == 'verify':
                        with lock:
                            state['sas'] = request['sas']
                            state['matched'] = False
                        pending_consent = request
                    else:
                        assert request.get('media') or request.get('bytes_total') == args.android_bytes, request
                        bridge.ReplyConsent(bridge.handle, request['request_id'].encode(), 1)
                elif kind in {'transfer.completed', 'transfer.failed', 'transfer.cancelled'}:
                    with lock:
                        state['terminal'] = event
                    print(kind, json.dumps(event.get('payload', event.get('error')), ensure_ascii=False), flush=True)
                    video = None
                elif kind == 'media.started':
                    next_frame = time.monotonic()
                    print('media.started', event['payload'], flush=True)
            with lock:
                matched = state['matched']
            if pending_consent and matched:
                bridge.ReplyConsent(bridge.handle, pending_consent['request_id'].encode(), 1)
                pending_consent = None
            status = bridge.decode(bridge.MediaStatus(bridge.handle))
            if status['state'] == 'streaming' and time.monotonic() >= next_stats:
                print('MEDIA', status, flush=True)
                next_stats = time.monotonic() + 2
            if status['state'] == 'streaming' and status['direction'] == 'send' and video and time.monotonic() >= next_frame:
                frame = video[video_index % len(video)]
                is_key = b'\x00\x00\x00\x01\x65' in frame or b'\x00\x00\x01\x65' in frame
                bridge.PushMedia(bridge.handle, ctypes.c_char_p(frame), len(frame), video_index * 33333, int(is_key))
                video_index += 1
                next_frame = time.monotonic() + 1 / 30
            n = bridge.ReadMedia(bridge.handle, buffer, len(buffer), ctypes.byref(pts), ctypes.byref(flags))
            if n:
                received_video.write(buffer.raw[:n])
                with lock:
                    state['media_frames'] += 1
            time.sleep(0.005)
    finally:
        received_video.close()
        bridge.Destroy(bridge.handle)
        server.shutdown()


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--library', type=Path, required=True)
    parser.add_argument('--root', type=Path, required=True)
    parser.add_argument('--bind', required=True)
    parser.add_argument('--port', type=int, default=43190)
    parser.add_argument('--secret', required=True)
    parser.add_argument('--video', type=Path)
    parser.add_argument('--android-bytes', type=int, default=1024*1024+17)
    run(parser.parse_args())
