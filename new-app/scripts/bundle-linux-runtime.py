#!/usr/bin/env python3
"""Bundle the Linux desktop/media runtime; retain host glibc and GPU drivers."""
import argparse
from collections import deque
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess

BASE = re.compile(r'^(?:ld-linux.*|lib(?:c|m|dl|pthread|rt|resolv|util|anl)\.so.*|libnss_.*|lib(?:GL|GLX|GLdispatch|EGL|GLES.*|vulkan)\.so.*)$')


def output(*args):
    return subprocess.check_output(args, text=True)


def elf(path):
    try:
        with path.open('rb') as stream:
            return stream.read(4) == b'\x7fELF'
    except (OSError, IsADirectoryError):
        return False


def bundle_runtime(bundle):
    bundle = bundle.resolve()
    runtime = bundle / 'runtime'
    if runtime.exists():
        shutil.rmtree(runtime)
    library = runtime / 'lib'
    library.mkdir(parents=True)
    sources = set()
    pending = deque(p for p in bundle.rglob('*') if elf(p))
    seen = set()

    def copy(source, target):
        source = Path(source)
        target.parent.mkdir(parents=True, exist_ok=True)
        if not target.exists():
            shutil.copy2(source, target, follow_symlinks=True)
            sources.add(str(source))
            if elf(target):
                pending.append(source)

    def tree(source, target):
        source = Path(source)
        if source.is_dir():
            shutil.copytree(source, target, dirs_exist_ok=True, symlinks=False)
            sources.add(str(source))
            pending.extend(p for p in source.rglob('*') if elf(p))

    plugins = Path(output('pkg-config', '--variable=pluginsdir', 'gstreamer-1.0').strip())
    for name in ['coreelements', 'app', 'x264', 'videoparsersbad', 'libav', 'videorate', 'videotestsrc', 'ximagesrc', 'pipewire']:
        source = plugins / ('libgst' + name + '.so')
        if not source.is_file():
            raise SystemExit(f'Missing required streaming plugin: {source}')
        copy(source, runtime / 'plugins' / source.name)
    converters = list(plugins.glob('libgstvideoconvert*.so'))
    if not converters:
        raise SystemExit('Missing GStreamer video conversion plugin')
    for source in converters + list(plugins.glob('libgstvideoscale.so')):
        copy(source, runtime / 'plugins' / source.name)
    for name in ['gst-inspect-1.0', 'gst-launch-1.0']:
        copy(shutil.which(name), runtime / 'bin' / name)

    libdir = Path(output('pkg-config', '--variable=libdir', 'gstreamer-1.0').strip())
    scanner = libdir / 'gstreamer1.0/gstreamer-1.0/gst-plugin-scanner'
    copy(scanner, runtime / 'bin/gst-plugin-scanner')
    for folder in ['pipewire-0.3', 'spa-0.2', 'gio/modules', 'gtk-3.0']:
        tree(libdir / folder, library / folder)
    tree('/usr/share/pipewire', runtime / 'share/pipewire')
    loaders = Path(output('pkg-config', '--variable=gdk_pixbuf_moduledir', 'gdk-pixbuf-2.0').strip())
    tree(loaders, runtime / 'pixbuf-loaders')
    copy(libdir / 'gdk-pixbuf-2.0/gdk-pixbuf-query-loaders', runtime / 'bin/gdk-pixbuf-query-loaders')
    for name in ['Adwaita', 'hicolor']:
        tree(Path('/usr/share/icons') / name, runtime / 'share/icons' / name)
    tree('/usr/share/glib-2.0/schemas', runtime / 'share/glib-2.0/schemas')
    for source in Path('/usr/share/fonts/truetype/dejavu').glob('DejaVuSans*.ttf'):
        copy(source, runtime / 'share/fonts' / source.name)
    config = runtime / 'etc/fonts/fonts.conf'
    config.parent.mkdir(parents=True)
    if Path('/etc/fonts/fonts.dtd').is_file():
        copy('/etc/fonts/fonts.dtd', config.parent / 'fonts.dtd')
    config.write_text('''<?xml version="1.0"?><!DOCTYPE fontconfig SYSTEM "fonts.dtd"><fontconfig>
<dir prefix="relative">../../share/fonts</dir><dir>/usr/share/fonts</dir><dir>/usr/local/share/fonts</dir>
<cachedir prefix="xdg">fontconfig</cachedir></fontconfig>''')

    cache = output('ldconfig', '-p')
    xtst = re.search(r'libXtst\.so\.6[^\n]*=> (\S+)', cache)
    if not xtst:
        raise SystemExit('Missing XTest runtime for X11 remote control')
    copy(xtst[1], library / 'libXtst.so.6')
    while pending:
        source = pending.popleft()
        resolved = str(source.resolve())
        if resolved in seen:
            continue
        seen.add(resolved)
        result = subprocess.run(['ldd', str(source)], capture_output=True, text=True)
        for line in result.stdout.splitlines():
            if '=> not found' in line:
                raise SystemExit('Unresolved build dependency: ' + line.strip())
            match = re.search(r'^\s*(\S+)\s+=>\s+(/\S+)', line)
            if not match:
                continue
            name, path = match.groups()
            if BASE.fullmatch(name) or Path(path).resolve().is_relative_to(bundle):
                continue
            copy(path, library / name)

    # Private RUNPATHs isolate bundled libraries from child host applications.
    # Do not globally export LD_LIBRARY_PATH: xdg-open/secret-tool use host libs.
    for path in bundle.rglob('*'):
        if not path.is_file() or not elf(path):
            continue
        relative = os.path.relpath(library, path.parent)
        paths = ['$ORIGIN', '$ORIGIN/' + relative]
        if path == bundle / 'croc_nearby_app':
            paths.append('$ORIGIN/lib')
        subprocess.run(['patchelf', '--set-rpath', ':'.join(paths), str(path)], check=True, capture_output=True)

    owners = subprocess.run(['dpkg-query', '-S', *sorted(sources)], capture_output=True, text=True)
    packages = set()
    for line in owners.stdout.splitlines():
        if ': ' in line:
            for name in line.split(': ', 1)[0].split(', '):
                packages.add(name.split(':')[0])
    licenses = runtime / 'licenses'
    licenses.mkdir()
    for package in sorted(packages):
        copyright = Path('/usr/share/doc') / package / 'copyright'
        if copyright.is_file():
            shutil.copy2(copyright, licenses / (package + '.txt'))
    package_versions = {}
    for package in sorted(packages):
        info = subprocess.run(['dpkg-query', '-W', '-f=${Version} ${source:Package} ${source:Version}', package], capture_output=True, text=True)
        package_versions[package] = info.stdout.strip()
    (licenses / 'SOURCE_PACKAGES.txt').write_text(
        'Runtime packages from Ubuntu 22.04 (Jammy). Original copyright/license notices are included here.\n'
        'Corresponding source packages and patches are available in the Ubuntu archive: https://archive.ubuntu.com/ubuntu/pool/\n'
        'Retrieve the matching source/version using apt-get source <source-package>=<source-version> with deb-src enabled.\n'
        + '\n'.join(name + ' ' + value for name, value in package_versions.items()) + '\n')
    manifest = {'package_versions': package_versions, 'baseline': 'Linux x86_64, glibc >= 2.35; host graphics/display and desktop services',
                'system_dependencies': ['glibc', 'GPU drivers', 'X11 or Wayland', 'D-Bus', 'BlueZ/NetworkManager for wireless discovery/P2P', 'xdg-desktop-portal for Wayland capture'],
                'packages': sorted(packages),
                'files': {str(p.relative_to(runtime)): hashlib.sha256(p.read_bytes()).hexdigest()
                          for p in runtime.rglob('*') if p.is_file()}}
    (runtime / 'MANIFEST.json').write_text(json.dumps(manifest, indent=2) + '\n')
    print(f'Bundled {len(manifest["files"])} runtime files with GTK, GStreamer, H.264 codecs and library dependencies.')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('bundle', type=Path)
    args = parser.parse_args()
    bundle_runtime(args.bundle)
