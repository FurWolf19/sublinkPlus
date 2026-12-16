import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

// 发布链的契约：版本号格式、镜像名、默认分支参数化、安装脚本指向 fork。
// 这些值分散在 workflow、脚本、Dockerfile 和文档里，任何一处漏改都会让发布或升级失效。

const read = (relativePath) => readFileSync(new URL(relativePath, import.meta.url), 'utf8');

test('VERSION uses the two-part v1.0 scheme', () => {
  assert.equal(read('../../VERSION').trim(), 'v1.0');
});

test('release workflow publishes to the fork image and parameterises the default branch', () => {
  const workflow = read('../../.github/workflows/build-release.yml');

  assert.ok(workflow.includes('IMAGE=njmlp/sublink-plus'), 'workflow 镜像名未改成 njmlp/sublink-plus');
  assert.ok(!workflow.includes('zerodeng/sublink-pro'), 'workflow 仍推上游镜像');
  assert.ok(workflow.includes('vars.DEFAULT_BRANCH'), '默认分支判断必须来自仓库变量 vars.DEFAULT_BRANCH');
  assert.ok(!workflow.includes("refs/heads/main"), 'workflow 仍硬编码 main 分支');
  assert.ok(
    workflow.includes('-t "$IMAGE:$GITHUB_REF_NAME" -t "$IMAGE:latest"'),
    'tag 发布必须同时推版本 tag 与 latest'
  );
});

test('release notes reference the fork image', () => {
  const notes = read('../../.github/scripts/release_notes.py');
  assert.ok(notes.includes('njmlp/sublink-plus'), 'release 正文镜像引用未更新');
  assert.ok(!notes.includes('zerodeng/sublink-pro'), 'release 正文仍引用上游镜像');
});

test('internal binary names stay unchanged so the image layout keeps working', () => {
  assert.match(read('../../Dockerfile'), /-o sublinkPro\b/);
  assert.match(read('../../Dockerfile'), /COPY --from=backend-builder \/app\/sublinkPro \/app\/sublinkPro/);
  assert.match(read('../../release.Dockerfile'), /\/app\/sublinkPro/);
  assert.match(read('../../release.Dockerfile'), /sublinkPro-linux-/);
});

test('install script and compose template point at the fork', () => {
  const install = read('../../install.sh');
  assert.ok(install.includes('FurWolf19/sublinkPlus'), 'install.sh 未指向 fork 仓库');
  assert.ok(!install.includes('ZeroDeng01'), 'install.sh 仍指向上游仓库');

  const compose = read('../../docker-compose.example.yml');
  assert.ok(compose.includes('njmlp/sublink-plus:latest'), 'compose 模板未使用 fork 镜像');
  assert.ok(!compose.includes('zerodeng/sublink-pro:latest'), 'compose 模板仍使用上游镜像');
});
