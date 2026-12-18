import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

// 对应 spec.md AC27、AC28。仓库没有前端渲染测试运行器（package.json 无 test 脚本），
// 因此这里用源码/资源契约测试守住三件可判定的事：
// 1. 两个语言包都补齐了新增键；
// 2. 设置组件确实把 payment_methods 纳入提交体，并提供可访问的新增/删除入口；
// 3. 新 UI 不写裸色值。
// 说明：这不能替代浏览器验证；实现完成后仍需按 frontend-craft 做四宽度与明暗主题检查。

const read = (relativePath) => readFileSync(new URL(relativePath, import.meta.url), 'utf8');
const readJSON = (relativePath) => JSON.parse(read(relativePath));

const componentSource = read('./PaymentSettings.jsx');
const zh = readJSON('../../../i18n/locales/zh-CN.json');
const en = readJSON('../../../i18n/locales/en-US.json');

const REQUIRED_KEYS = [
  'settings.paymentPanel.fields.paymentMethods',
  'settings.paymentPanel.fields.paymentMethodsHelper',
  'settings.paymentPanel.fields.paymentTypeLegacyHelper',
  'settings.paymentPanel.methods.typeLabel',
  'settings.paymentPanel.methods.labelLabel',
  'settings.paymentPanel.methods.add',
  'settings.paymentPanel.methods.remove',
  'settings.paymentPanel.methods.empty',
  'settings.paymentPanel.methods.limit',
  'settings.paymentPanel.presets.alipay',
  'settings.paymentPanel.presets.wxpay',
  'settings.paymentPanel.presets.hint',
  'settings.paymentPanel.messages.invalidMethods'
];

const dig = (locale, keyPath) =>
  keyPath.split('.').reduce((node, part) => (node && typeof node === 'object' ? node[part] : undefined), locale);

test('both locales define every payment method key', () => {
  for (const key of REQUIRED_KEYS) {
    const zhValue = dig(zh, key);
    const enValue = dig(en, key);
    assert.equal(typeof zhValue, 'string', `zh-CN 缺少 ${key}`);
    assert.equal(typeof enValue, 'string', `en-US 缺少 ${key}`);
    assert.ok(zhValue.trim().length > 0, `zh-CN 的 ${key} 为空`);
    assert.ok(enValue.trim().length > 0, `en-US 的 ${key} 为空`);
  }
});

test('payment settings submits the payment_methods field', () => {
  assert.ok(
    /payment_methods\s*:/.test(componentSource),
    '保存请求没有提交 payment_methods'
  );
  assert.match(componentSource, /paymentMethods/, '组件没有使用支付方式列表状态');
});

test('payment method rows expose accessible add and remove controls', () => {
  assert.match(componentSource, /AddIcon/, '缺少新增支付方式按钮');
  assert.match(componentSource, /aria-label=/, '删除按钮缺少可访问名称');
  assert.match(componentSource, /settings\.paymentPanel\.methods\./, '支付方式文案没有走 i18n');
  assert.match(componentSource, /presets\./, '缺少快速预设入口');
});

test('payment settings keeps the legacy single field working', () => {
  assert.match(componentSource, /payment_type\s*:/, '旧 payment_type 字段不再提交，旧配置兼容被破坏');
});

test('payment settings uses theme tokens instead of raw colors', () => {
  assert.ok(!/#[0-9a-fA-F]{3,8}\b/.test(componentSource), '组件出现裸十六进制颜色');
  assert.ok(!/rgba?\(/.test(componentSource), '组件出现裸 rgb()/rgba() 颜色');
});
