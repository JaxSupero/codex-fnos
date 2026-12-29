"""Offline tests: python3 -I -B tools/test_sync_fpk.py"""
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('sync_fpk', Path(__file__).with_name('sync-fpk.py'))
fpk = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fpk)

ACTIONS = {
    'GITHUB_ACTIONS': 'true', 'GITHUB_REPOSITORY': 'JaxSupero/codex-fnos',
    'GITHUB_REF': 'refs/heads/main',
    'GITHUB_WORKFLOW_REF': 'JaxSupero/codex-fnos/.github/workflows/sync-fpk.yml@refs/heads/main',
}


def draft(rid, tag, sha):
    return dict(id=rid, tag_name=tag, target_commitish=sha, draft=True,
                author={'login': 'github-actions[bot]'}, body=fpk.debug_body(sha))


class DraftTests(unittest.TestCase):
    def setUp(self):
        def start(mocked):
            value = mocked.start()
            self.addCleanup(mocked.stop)
            return value

        start(patch.dict(os.environ, ACTIONS, clear=True))
        self.api = start(patch.object(fpk, 'github'))
        self.log = start(patch('sys.stdout', new_callable=io.StringIO))
        self.old = [draft(*fields) for fields in fpk.HISTORICAL_DRAFTS]

    def test_exact_sections(self):
        for version, text in [('1.1.0', 'dsh'), ('1.1.1', '网关'), ('1.2.0', '授权'), ('1.3.0', '回收站')]:
            notes = fpk.release_notes(version)
            self.assertTrue(notes.startswith(f'## 更新日志 · {version}\n\n'))
            self.assertIn(text, notes)
            self.assertEqual(notes.count('## '), 1)
        with patch.object(fpk, 'CHANGELOG') as changelog:
            for text in ['## 1.3.00\n错版', '## 1.3.0\n \n## 1.2.0\n旧版', '## 1.3.0\n甲\n## 1.3.0\n乙']:
                changelog.read_text.return_value = text
                with self.assertRaises(SystemExit):
                    fpk.sync('1.3.0', {}, 'a' * 40, '1-1')
                self.api.assert_not_called()

    def test_new_draft_survives_old_errors(self):
        sha = 'a' * 40
        files = {'test.fpk': b'package', 'SHA256SUMS.txt': b'checksums'}
        assets = [dict(name=k, state='uploaded', size=len(v), digest='sha256:' + hashlib.sha256(v).hexdigest())
                  for k, v in files.items()]
        expected = (f'仅供本地调试，请勿发布或分发。\n\nSource: `{sha}` · `fnpack --nosign`\n\n'
                    '校验：`sha256sum -c SHA256SUMS.txt`\n\n' + fpk.release_notes('1.3.0'))
        saved = dict(id=99, tag_name='debug-v1.3.0-1-1', draft=True, body=expected, assets=assets)
        self.api.side_effect = [saved, *assets, saved, SystemExit('HTTP 404'), OSError('private'), None]
        self.assertEqual(fpk.sync('1.3.0', files, sha, '1-1')[1], saved['tag_name'])
        meta = json.loads(self.api.call_args_list[0].args[3])
        self.assertIs(meta['draft'], True)
        self.assertEqual(meta['body'], expected)
        self.assertEqual(self.log.getvalue().count('::warning::'), 3)
        self.assertNotIn('private', self.log.getvalue())
        self.assertEqual([c.args[1] for c in self.api.call_args_list], ['POST'] * 3 + ['GET'] * 4)

    def test_failed_new_verification_blocks_backfill(self):
        sha = 'a' * 40
        body = fpk.debug_body(sha) + '\n\n' + fpk.release_notes('1.3.0')
        for saved_body, error in [('wrong notes', 'release notes'), (body, 'Size mismatch')]:
            self.api.reset_mock()
            saved = dict(id=99, tag_name='debug-v1.3.0-1-1', draft=True, body=saved_body, assets=[])
            self.api.side_effect = [saved, {'state': 'uploaded'}, saved]
            with self.assertRaisesRegex(SystemExit, error):
                fpk.sync('1.3.0', {'test.fpk': b'package'}, sha, '1-1')
            self.assertEqual(self.api.call_count, 3)

    def test_no_backfill_outside_scope(self):
        fpk.backfill_notes('1.2.0')
        fpk.backfill_notes('1.3.1')
        for key in ACTIONS:
            with patch.dict(os.environ, {key: 'other'}):
                fpk.backfill_notes('1.3.0')
        with patch.dict(os.environ, {}, clear=True):
            fpk.backfill_notes('1.3.0')
        self.api.assert_not_called()

    def test_body_only_and_idempotent(self):
        versions = {501657936: '1.1.0', 501679739: '1.1.1', 501744270: '1.2.0'}
        responses = []
        paths = []
        already_updated = []
        for original, (rid, version) in zip(self.old, versions.items()):
            path = f'{fpk.RELEASES}/{rid}'
            updated = dict(original, body=original['body'] + '\n\n' + fpk.release_notes(version))
            responses.extend([original, updated, updated])
            already_updated.append(updated)
            paths.append(path)
        self.api.side_effect = responses + already_updated
        fpk.backfill_notes('1.3.0')
        fpk.backfill_notes('1.3.0')
        expected = [(method, path) for path in paths for method in ('GET', 'PATCH', 'GET')]
        calls = self.api.call_args_list
        self.assertEqual([c.args[1:3] for c in calls], expected + [('GET', p) for p in paths])
        for call, updated in zip(calls[1:9:3], already_updated):
            self.assertEqual(json.loads(call.args[3]), {'body': updated['body']})
        self.assertEqual(self.log.getvalue(), '')

    def test_mismatch_and_manual_edits_are_never_touched(self):
        for change in [dict(id=1), dict(draft=False), dict(draft=1), dict(tag_name='other'),
                       dict(author={'login': 'other'}), dict(author=None), dict(target_commitish='main'),
                       dict(body=fpk.debug_body('a' * 40)), dict(body='手动编辑'), dict(body='已有更新日志')]:
            self.api.side_effect = [dict(item, **change) for item in self.old]
            fpk.backfill_notes('1.3.0')
        self.assertTrue(all(c.args[1] == 'GET' for c in self.api.call_args_list))

    def test_failed_patch_or_verification_does_not_retry(self):
        first, second, third = self.old
        self.api.side_effect = [first, SystemExit('private'), second, {}, second,
                                third, {}, dict(third, draft=False)]
        fpk.backfill_notes('1.3.0')
        self.assertEqual([c.args[1] for c in self.api.call_args_list],
                         ['GET', 'PATCH', 'GET', 'PATCH', 'GET', 'GET', 'PATCH', 'GET'])
        self.assertEqual(self.log.getvalue().count('::warning::'), 3)
        self.assertNotIn('private', self.log.getvalue())


if __name__ == '__main__':
    unittest.main()
