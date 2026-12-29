#!/usr/bin/env python3
"""Store one Codex NAS FPK + checksum in a new GitHub draft. Never publish."""
import argparse
import hashlib
import http.client
import io
import json
import os
from pathlib import Path
import re
import tarfile
from urllib.parse import urlencode

REPO = 'JaxSupero/codex-fnos'
API = 'api.github.com'
UPLOADS = 'uploads.github.com'
RELEASES = f'/repos/{REPO}/releases'


def require(ok, message):
    if not ok:
        raise SystemExit(message)


def package(path):
    require(path.suffix == '.fpk' and not path.is_symlink() and path.is_file(), 'Expected a regular .fpk file')
    require(0 < path.stat().st_size <= 64 << 20, 'Unexpected FPK size')
    data = path.read_bytes()
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:*') as outer:
        manifest = outer.extractfile('manifest').read().decode('utf-8')
        fields = dict(line.split('=', 1) for line in manifest.splitlines() if '=' in line)
        fields = {k.strip(): v.strip() for k, v in fields.items()}
        version = fields.get('version', '')
        require(fields.get('appname') == 'codex-nas' and fields.get('platform') == 'x86', 'Unexpected app or target')
        require(re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+', version), 'Invalid app version')
        require(outer.getmember('cmd/main').mode & 0o111, 'Missing executable lifecycle entry')
        with tarfile.open(fileobj=outer.extractfile('app.tgz'), mode='r|gz') as inner:
            files = {member.name: member for member in inner if member.isfile()}
            require({'ui/config', 'ui/console/index.html', 'ui/console/console.js', 'bin/codex-console'} <= files.keys(), 'Incomplete FPK')
            require(files['bin/codex-console'].mode & 0o111, 'Console is not executable')
    filename = f'codex-nas-{version}-x86_64-debug.fpk'
    digest = hashlib.sha256(data).hexdigest()
    return version, {filename: data, 'SHA256SUMS.txt': f'{digest}  {filename}\n'.encode()}


def github(host, method, path, body=None, mime='application/json'):
    # Use fixed GitHub hosts; never forward the authorization header on redirects.
    token = os.getenv('GH_TOKEN') or os.getenv('GITHUB_TOKEN')
    require(token, 'GitHub authentication required. In Actions this is supplied automatically.')
    conn = http.client.HTTPSConnection(host, timeout=75)
    try:
        conn.request(method, path, body=body, headers={
            'Authorization': 'Bearer ' + token, 'User-Agent': 'codex-fnos-build',
            'Accept': 'application/vnd.github+json', 'Content-Type': mime,
        })
        response = conn.getresponse()
        require(response.status in (200, 201), f'GitHub {method} returned HTTP {response.status}')
        return json.loads(response.read())
    finally:
        conn.close()


def sync(version, files, commit, run):
    tag = f'debug-v{version}-{run}'
    meta = dict(tag_name=tag, target_commitish=commit, name=f'Codex NAS {version} · x86_64 · {run} (local debug)',
                draft=True, prerelease=True,
                body=f'仅供本地调试，请勿发布或分发。\n\nSource: `{commit}` · `fnpack --nosign`\n\n校验：`sha256sum -c SHA256SUMS.txt`')
    created = github(API, 'POST', RELEASES, json.dumps(meta).encode())
    rid = created['id']
    require(isinstance(rid, int) and created.get('draft') is True, 'Expected an unpublished draft')
    print('Created a new draft. If sync fails, inspect the incomplete draft before retrying.')
    for name, data in files.items():
        mime = 'text/plain' if name.endswith('.txt') else 'application/octet-stream'
        url = f'{RELEASES}/{rid}/assets?' + urlencode({'name': name})
        asset = github(UPLOADS, 'POST', url, data, mime)
        require(asset.get('state') == 'uploaded', 'Upload incomplete: ' + name)
    saved = github(API, 'GET', f'{RELEASES}/{rid}')
    require(saved.get('draft') is True and saved.get('tag_name') == tag, 'Draft verification failed')
    assets = {a['name']: a for a in saved['assets']}
    for name, data in files.items():
        item = assets.get(name, {})
        require(item.get('state') == 'uploaded' and item.get('size') == len(data), 'Size mismatch: ' + name)
        require(item.get('digest') == 'sha256:' + hashlib.sha256(data).hexdigest(), 'GitHub digest mismatch: ' + name)
    return f'https://github.com/{REPO}/releases', tag


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('file', type=Path)
    parser.add_argument('--check-only', action='store_true', help='Validate package locally without uploading')
    parser.add_argument('--commit', default=os.getenv('GITHUB_SHA', ''), help='40-digit source commit ID')
    args = parser.parse_args()
    version, files = package(args.file)
    checksum = files['SHA256SUMS.txt'].decode().strip()
    print(checksum, flush=True)
    if args.check_only:
        return
    require(os.getenv('GITHUB_REPOSITORY', REPO) == REPO, 'Wrong repository')
    require(re.fullmatch('[0-9a-f]{40}', args.commit), 'Expected the full source commit ID')
    if os.getenv('GITHUB_ACTIONS') == 'true':
        require(os.getenv('GITHUB_REF') == 'refs/heads/main', 'Only main can create build drafts')
        run = os.environ['GITHUB_RUN_ID'] + '-' + os.environ['GITHUB_RUN_ATTEMPT']
        require(re.fullmatch('[0-9]+-[0-9]+', run), 'Bad run ID')
    else:
        run = 'local-' + checksum[:16]
    url, tag = sync(version, files, args.commit, run)
    print('Verified both draft assets:', tag, url)
    if os.getenv('GITHUB_STEP_SUMMARY'):
        with open(os.environ['GITHUB_STEP_SUMMARY'], 'a', encoding='utf-8') as summary:
            print(f'### [FPK 同步成功 · Release 草稿]({url})\n\n`{tag}` · 仅仓库写入者可见。\n\n`{checksum}`', file=summary)


if __name__ == '__main__':
    main()
