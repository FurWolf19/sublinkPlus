import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

// 品牌展示统一为 SublinkPlus，链接指向 fork。内部标识（备份前缀、localStorage 键、
// 导出文件名、二进制名）保持不变，所以这里只检查用户在界面上能看到的文案与链接。

const read = (relativePath) => readFileSync(new URL(relativePath, import.meta.url), 'utf8');

const BRAND = 'SublinkPlus';
const PROJECT_URL = 'https://github.com/FurWolf19/sublinkPlus';

test('brand footers show SublinkPlus without a version and link to the fork', () => {
  for (const file of ['./ui-component/cards/AuthFooter.jsx', './layout/MainLayout/Footer.jsx']) {
    const source = read(file);
    assert.match(source, new RegExp(BRAND), `${file} 缺少新品牌名`);
    assert.ok(source.includes(PROJECT_URL), `${file} 项目链接未指向 ${PROJECT_URL}`);
    assert.ok(!source.includes('ZeroDeng01'), `${file} 仍指向上游仓库`);
    assert.ok(!/\bversion\b/.test(source), `${file} 品牌处仍展示版本号`);
  }
});

test('sidebar brand card keeps the functional version panel', () => {
  const source = read('./layout/MainLayout/Sidebar/MenuCard/index.jsx');
  assert.match(source, new RegExp(BRAND), '侧栏品牌卡缺少新品牌名');
  assert.ok(source.includes(PROJECT_URL), '侧栏项目链接未指向 fork');
  assert.ok(!source.includes('ZeroDeng01'), '侧栏仍指向上游项目');
  assert.ok(source.includes('currentSystemVersion'), '系统更新面板必须保留当前版本显示');
});

test('logo alt text and svg titles use the new brand', () => {
  assert.match(read('./ui-component/Logo.jsx'), /alt="SublinkPlus"/);

  for (const file of ['./assets/images/logo.svg', './assets/images/logo-dark.svg', '../public/images/favicon.svg']) {
    const source = read(file);
    assert.ok(!source.includes('SublinkPro'), `${file} 仍含旧品牌名`);
    assert.match(source, /<title[^>]*>SublinkPlus<\/title>/, `${file} 的 title 未更新`);
    assert.match(source, /<svg[\s\S]*viewBox=/, `${file} 不是可渲染的 SVG`);
  }
});

test('html shell and document metadata use the new brand', () => {
  const html = read('../index.html');
  assert.ok(!/Sublink\s*Pro|SublinkPro/.test(html), 'index.html 仍含旧品牌名');
  assert.match(html, /<title>SublinkPlus/);
  assert.match(html, /apple-mobile-web-app-title" content="SublinkPlus"/);
});

test('user-facing i18n strings use the new brand, internal identifiers do not change', () => {
  const allowedInternal = new Set([
    'settings.backup.s3.prefixHelper',
    'settings.backup.form.remotePathHelper'
  ]);

  const collect = (node, path, found) => {
    if (typeof node === 'string') {
      if (node.includes('SublinkPro')) found.push(path);
      return;
    }
    if (node && typeof node === 'object') {
      for (const [key, value] of Object.entries(node)) {
        collect(value, path ? `${path}.${key}` : key, found);
      }
    }
  };

  for (const file of ['./i18n/locales/zh-CN.json', './i18n/locales/en-US.json']) {
    const strings = JSON.parse(read(file));
    const found = [];
    collect(strings, '', found);
    const unexpected = found.filter((path) => !allowedInternal.has(path));
    assert.deepEqual(unexpected, [], `${file} 仍在使用旧品牌名: ${unexpected.join(', ')}`);

    assert.ok(strings.settings.cloudflareTunnel.subheader.includes(BRAND), `${file} 的 Cloudflare 说明未更新品牌`);
    assert.ok(strings.settings.subStore.alerts.sidecar.includes(BRAND), `${file} 的 Sub-Store 说明未更新品牌`);
    assert.ok(strings.skill.downloadDialogMessage.includes(BRAND), `${file} 的 AI 技能包文案未更新品牌`);
  }

  // 备份对象前缀是内部标识，改品牌时不能动它，否则既有备份路径全部失效。
  const backup = read('./views/settings/components/BackupSettings.jsx');
  assert.match(backup, /SublinkPro/);
});
