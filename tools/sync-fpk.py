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
CHANGELOG = Path(__file__).resolve().parents[1] / 'CHANGELOG.md'
HISTORICAL_DRAFTS = (
    (501657936, 'debug-v1.1.0-52415915123-1', 'b2b64318631d9e3ab4dfffb5a2550c459d72a696'),
    (501679739, 'debug-v1.1.1-52419579244-1', '6b7988977e67280e7aaebcf33d1188ca2534f2ce'),
    (501744270, 'debug-v1.2.0-52430079242-1', '4f5bdf816fefda7932e789c4ee417921406c6873'),
)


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


def github(host, method, path, body=None, mime='application/json', *, timeout=75):
    # Use fixed GitHub hosts; never forward the authorization header on redirects.
    token = os.getenv('GH_TOKEN') or os.getenv('GITHUB_TOKEN')
    require(token, 'GitHub authentication required. In Actions this is supplied automatically.')
    conn = http.client.HTTPSConnection(host, timeout=timeout)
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


def release_notes(version):
    text = CHANGELOG.read_text(encoding='utf-8')
    matches = []
    # Only an exact `## x.y.z` heading matches. Stop at the next H1 or H2.
    for section in re.split(r'(?m)(?=^ {0,3}#{1,2}(?:[ \t]|$))', text):
        heading, _, body = section.partition('\n')
        if heading.strip() == f'## {version}':
            matches.append(body.strip())
    require(len(matches) == 1 and matches[0], f'Expected one nonempty CHANGELOG.md section: ## {version}')
    return f'## 更新日志 · {version}\n\n{matches[0]}'


def debug_body(commit):
    return f'仅供本地调试，请勿发布或分发。\n\nSource: `{commit}` · `fnpack --nosign`\n\n校验：`sha256sum -c SHA256SUMS.txt`'


def matches_draft(item, rid, tag, commit):
    return (item.get('id') == rid and item.get('draft') is True and item.get('tag_name') == tag
            and item.get('target_commitish') == commit
            and (item.get('author') or {}).get('login') == 'github-actions[bot]')


def backfill_notes(version):
    if not (version == '1.3.0' and os.getenv('GITHUB_ACTIONS') == 'true'
            and os.getenv('GITHUB_REPOSITORY') == REPO and os.getenv('GITHUB_REF') == 'refs/heads/main'
            and os.getenv('GITHUB_WORKFLOW_REF') == f'{REPO}/.github/workflows/sync-fpk.yml@refs/heads/main'):
        return
    for rid, tag, commit in HISTORICAL_DRAFTS:
        path = f'{RELEASES}/{rid}'
        try:
            item = github(API, 'GET', path, timeout=10)
            if not matches_draft(item, rid, tag, commit):
                print(f'::warning::Skipping historical draft {rid}: metadata mismatch.')
                continue
            body = item.get('body') or ''
            if '更新日志' in body:
                continue
            if body != debug_body(commit):
                print(f'::warning::Skipping historical draft {rid}: original body changed.')
                continue
            old_version = tag.removeprefix('debug-v').split('-', 1)[0]
            updated = body + '\n\n' + release_notes(old_version)
            github(API, 'PATCH', path, json.dumps({'body': updated}).encode(), timeout=10)
            saved = github(API, 'GET', path, timeout=10)
            if not matches_draft(saved, rid, tag, commit) or saved.get('body') != updated:
                print(f'::warning::Could not verify notes for historical draft {rid}.')
        except (SystemExit, Exception):
            # github() raises SystemExit for HTTP errors. Never log response data or fail the new build.
            print(f'::warning::Could not complete release notes backfill for historical draft {rid}.')


def sync(version, files, commit, run):
    tag = f'debug-v{version}-{run}'
    meta = dict(tag_name=tag, target_commitish=commit, name=f'Codex NAS {version} · x86_64 · {run} (local debug)',
                draft=True, prerelease=True,
                body=debug_body(commit) + '\n\n' + release_notes(version))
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
    require(saved.get('body') == meta['body'], 'Draft release notes verification failed')
    assets = {a['name']: a for a in saved['assets']}
    for name, data in files.items():
        item = assets.get(name, {})
        require(item.get('state') == 'uploaded' and item.get('size') == len(data), 'Size mismatch: ' + name)
        require(item.get('digest') == 'sha256:' + hashlib.sha256(data).hexdigest(), 'GitHub digest mismatch: ' + name)
    backfill_notes(version)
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
