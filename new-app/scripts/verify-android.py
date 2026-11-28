"""Validate packaged native libraries, including the on-device loader contract."""
import argparse
from pathlib import Path
import re
import subprocess
import tempfile
import zipfile


def verify(apk: Path):
    with zipfile.ZipFile(apk) as archive, tempfile.TemporaryDirectory() as scratch:
        abis = {name.split('/')[1] for name in archive.namelist()
                if name.startswith('lib/') and name.endswith('/libcroc_native.so')}
        assert abis, 'APK is missing croc native provider'
        for abi in sorted(abis):
            for name in ['libcroc_engine.so', 'libcroc_native.so', 'libflutter.so']:
                entry = f'lib/{abi}/{name}'
                assert entry in archive.namelist(), f'Missing {entry}'
                local = Path(scratch) / name
                local.write_bytes(archive.read(entry))
                dynamic = subprocess.check_output(['readelf', '-d', str(local)], text=True)
                needed = re.findall(r'\(NEEDED\).*?\[(.*?)\]', dynamic)
                assert all('/' not in item for item in needed), f'{entry} has build-machine dependencies: {needed}'
                if name == 'libcroc_native.so':
                    assert 'libcroc_engine.so' in needed, f'Provider not linked to croc: {needed}'
                if name == 'libcroc_engine.so':
                    assert '(SONAME)' in dynamic and '[libcroc_engine.so]' in dynamic, 'Missing croc SONAME'
            print(f'{abi}: packaged engine, JNI provider and Flutter; dependency names are relocatable')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('apk', type=Path)
    verify(parser.parse_args().apk)
