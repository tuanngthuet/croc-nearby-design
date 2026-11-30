"""Wake an authorized fixture and accept only Croc's runtime permission prompts.

Capture consent, P2P invitations, pickers and unrelated apps are left alone.
No power settings or lock-screen settings are changed.
"""
import argparse
import re
import subprocess
import time
import xml.etree.ElementTree as ET

parser = argparse.ArgumentParser()
parser.add_argument('--adb', default='adb')
parser.add_argument('--serial', required=True)
parser.add_argument('--seconds', type=int, default=120)
args = parser.parse_args()
command = [args.adb, '-s', args.serial]

def adb(*arguments):
    return subprocess.run(command + list(arguments), capture_output=True, timeout=8)

until = time.monotonic() + args.seconds
granted_count = 0
try:
    while time.monotonic() < until:
        adb('shell', 'input', 'keyevent', 'KEYCODE_WAKEUP')
        adb('shell', 'wm', 'dismiss-keyguard')
        adb('shell', 'uiautomator', 'dump', '/data/local/tmp/croc-permission-test.xml')
        raw = adb('exec-out', 'cat', '/data/local/tmp/croc-permission-test.xml').stdout
        try:
            nodes = list(ET.fromstring(raw).iter('node'))
            prompt = any(('Allow Croc to find, connect to,' in n.get('text', '') or
                          'Allow Croc to send you notifications' in n.get('text', ''))
                         for n in nodes)
            if prompt:
                for node in nodes:
                    if node.get('text') == 'Allow' and node.get('package') == 'com.google.android.permissioncontroller':
                        x1, y1, x2, y2 = map(int, re.findall(r'\d+', node.get('bounds')))
                        adb('shell', 'input', 'tap', str((x1 + x2) // 2), str((y1 + y2) // 2))
                        print('Granted authorized Croc fixture runtime permission', flush=True)
                        granted_count += 1
        except ET.ParseError:
            pass
        if granted_count >= 2:
            break
        time.sleep(4)
finally:
    adb('shell', 'rm', '-f', '/data/local/tmp/croc-permission-test.xml')
