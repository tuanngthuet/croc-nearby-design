#!/usr/bin/env python3
"""Check a distributable APK's signature, manifest and embedded push configuration."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
from urllib.parse import urlparse
import zipfile


def build_tool(name):
    sdk = Path(os.environ.get('ANDROID_HOME') or os.environ.get('ANDROID_SDK_ROOT') or Path.home() / 'Android/Sdk')
    versions = sorted((sdk / 'build-tools').glob('*'), key=lambda p: tuple(int(x) for x in re.findall(r'\d+', p.name)))
    preferred = sdk / 'build-tools' / '36.0.0'
    if (preferred / name).is_file():
        return str(preferred / name)
    for version in reversed(versions):
        if (version / name).is_file():
            return str(version / name)
    raise SystemExit(f'Missing Android build tool: {name}')


def verify(apk, version=None):
    cert = subprocess.check_output([build_tool('apksigner'), 'verify', '--verbose', '--print-certs', str(apk)], text=True)
    if 'Android Debug' in cert or 'androiddebugkey' in cert.lower():
        raise SystemExit('Refusing to publish an APK signed with a debug certificate')
    badging = subprocess.check_output([build_tool('aapt'), 'dump', 'badging', str(apk)], text=True)
    if "name='com.tuanngthuet.croc_nearby_app'" not in badging or 'application-debuggable' in badging:
        raise SystemExit('APK must be the main package with debugging disabled')
    if version and f"versionName='{version}'" not in badging:
        raise SystemExit('APK version does not match the release tag')
    config = json.loads((Path(__file__).resolve().parents[1] / 'bridge/firebase-config.json').read_text())
    endpoint = urlparse(config.get('push_endpoint', ''))
    if endpoint.scheme != 'https' or not endpoint.hostname or not config.get('push_secret'):
        raise SystemExit('Published builds require the configured HTTPS push backend')
    if config.get('private_key') or config.get('client_email'):
        raise SystemExit('Firebase service-account credentials must not be embedded in a published build')
    with zipfile.ZipFile(apk) as archive:
        for name in archive.namelist():
            if name.endswith('/libcroc_engine.so'):
                if b'-----BEGIN PRIVATE KEY-----' in archive.read(name):
                    raise SystemExit('Private-key PEM detected in the packaged engine')
    fingerprint = re.search(r'certificate SHA-256 digest:\s*([0-9a-fA-F]{64})', cert, re.I)
    if not fingerprint:
        raise SystemExit('Missing APK signer SHA-256 fingerprint in apksigner output:\n' + cert)
    print('APK release signature verified; debugging disabled; no Firebase service-account key embedded.')
    print('Signer certificate SHA-256: ' + fingerprint[1])
    return fingerprint[1]


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('apk', type=Path)
    parser.add_argument('--version')
    parser.add_argument('--certificate-out', type=Path)
    args = parser.parse_args()
    fingerprint = verify(args.apk, args.version)
    if args.certificate_out:
        args.certificate_out.write_text('Croc Android release signing certificate\nSHA-256: ' + fingerprint + '\n')
