import assert from 'node:assert/strict';
import test from 'node:test';
import {
  GITHUB_RELEASES_API,
  getVersionChannel,
  getVersionSource,
  getVersionUpdate
} from './githubReleases.js';

// v1.0 起版本号只有两段，更新检查必须同时兼容旧的三段版本。
// 这些用例固定识别与比较规则，避免把 v1.0 当成未知版本而静默关闭更新提示。

const release = (tag_name, extra = {}) => ({
  tag_name,
  published_at: '2026-12-01T12:00:00Z',
  draft: false,
  prerelease: false,
  ...extra
});

test('two-part versions are stable versions', () => {
  assert.equal(getVersionChannel('v1.0'), 'stable');
  assert.equal(getVersionChannel('1.0'), 'stable');
  assert.equal(getVersionChannel('v1.0.0'), 'stable');
  assert.equal(getVersionSource('v1.0'), `${GITHUB_RELEASES_API}/latest`);
  assert.equal(getVersionSource('1.1'), `${GITHUB_RELEASES_API}/latest`);
});

test('unknown identifiers stay unclassified', () => {
  assert.equal(getVersionChannel('dev'), 'dev');
  assert.equal(getVersionChannel('pre-261125000000'), 'preview');
  assert.equal(getVersionChannel('4a211cb'), null);
  assert.equal(getVersionChannel('v1'), null);
  assert.equal(getVersionSource('4a211cb'), null);
});

test('two-part comparison defaults the missing patch to zero', () => {
  assert.deepEqual(getVersionUpdate('v1.0', release('v1.1')), { latestVersion: 'v1.1', hasUpdate: true });
  assert.equal(getVersionUpdate('v1.0', release('v1.0')).hasUpdate, false);
  assert.equal(getVersionUpdate('v1.0', release('v1.0.0')).hasUpdate, false);
  assert.equal(getVersionUpdate('v1.0.0', release('v1.0')).hasUpdate, false);
  assert.equal(getVersionUpdate('v1.0', release('v1.0.1')).hasUpdate, true);
  assert.equal(getVersionUpdate('v1.0', release('v2.0')).hasUpdate, true);
  assert.equal(getVersionUpdate('v2.0', release('v1.9')).hasUpdate, false);
});

test('numeric comparison is not string comparison', () => {
  assert.equal(getVersionUpdate('v1.9', release('v1.10')).hasUpdate, true);
  assert.equal(getVersionUpdate('v1.10', release('v1.9')).hasUpdate, false);
  assert.equal(getVersionUpdate('v1.0', release('v1.10')).hasUpdate, true);
});

test('latest prerelease never triggers a stable update', () => {
  assert.equal(getVersionUpdate('v1.0', release('v1.1', { prerelease: true })), null);
  assert.equal(getVersionUpdate('v1.0', { ...release('v1.1'), draft: true }), null);
  assert.equal(getVersionUpdate('v1.0', null), null);
});
