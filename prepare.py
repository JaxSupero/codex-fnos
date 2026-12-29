#!/usr/bin/env python3
"""Re-create the vendored build inputs from exact upstream archives."""
import hashlib
import io
import os
from pathlib import Path, PurePosixPath
import re
import tarfile
import urllib.request

ROOT = Path(__file__).resolve().parent
UI = ROOT / 'app/ui/console/vendor'
GO = ROOT / 'backend/vendor'
NPM = 'https://registry.npmjs.org/'
GH = 'https://codeload.github.com/'


def archive(url, algorithm, expected):
    with urllib.request.urlopen(url, timeout=45) as response:
        data = response.read(16 << 20)
    if hashlib.new(algorithm, data).hexdigest() != expected:
        raise RuntimeError(f'Archive digest mismatch: {url}')
    return tarfile.open(fileobj=io.BytesIO(data), mode='r:gz')


def extract_file(bundle, member, output):
    item = bundle.getmember(member)
    if not item.isfile():
        raise RuntimeError(f'Not a regular file: {member}')
    output.parent.mkdir(parents=True, exist_ok=True)
    with bundle.extractfile(item) as f:
        output.write_bytes(f.read())


def main():
    mappings = {
        'vue.LICENSE', 'vue.runtime.global.prod.js', 'xterm.LICENSE',
        'xterm.js', 'xterm.css', 'addon-fit.LICENSE', 'addon-fit.js', 'trim.js',
    }
    sources = (UI / 'SOURCES.txt').read_text(encoding='utf-8') + '\n'
    for url, digest, lines in re.findall(r'^  (https://[^\s]+)\n  SHA-512: ([0-9a-f]{128})\n((?:  package/[^\n]+\n)+)', sources, re.M):
        if not url.startswith(NPM):
            raise RuntimeError('Unexpected dependency source')
        with archive(url, 'sha512', digest) as bundle:
            for line in lines.strip().splitlines():
                member, dest = line.strip().split(' -> ')
                if dest not in mappings:
                    raise RuntimeError(f'Unexpected destination: {dest}')
                extract_file(bundle, member, UI / dest)
                mappings.remove(dest)
    if mappings:
        raise RuntimeError(f'Missing vendor assets: {mappings}')
    modules = [
        ('creack/pty', '1.1.24', '76c93cd32c148c6ab86c7f8ddfeb000083ebf4852af62731e3f1aecb7c22c782', '1.18'),
        ('gorilla/websocket', '1.5.3', '707f217e9a46c516c289b71c45a4e51b11b5e0fcec54c1fbfecde47b8a001799', '1.12'),
    ]
    index = ''
    for slug, version, digest, lang in modules:
        path = 'github.com/' + slug
        tree = f'{slug.split("/")[1]}-{version}'
        with archive(f'{GH}{slug}/tar.gz/refs/tags/v{version}', 'sha256', digest) as bundle:
            for item in bundle:
                name = PurePosixPath(item.name)
                if name.parent.as_posix() == tree and item.isfile() and (name.suffix == '.go' or name.name == 'LICENSE'):
                    extract_file(bundle, item.name, GO / path / name.name)
        index += f'# {path} v{version}\n## explicit; go {lang}\n{path}\n'
    (GO / 'modules.txt').write_text(index)
    for command in (ROOT / 'cmd').iterdir():
        if command.is_file():
            os.chmod(command, 0o755)
    for subdir in ('app/bin', 'app/ui/images', 'app/server', 'app/www', 'wizard'):
        (ROOT / subdir).mkdir(parents=True, exist_ok=True)
    import runpy
    runpy.run_path(str(ROOT / 'make-icons.py'))


if __name__ == '__main__':
    main()
