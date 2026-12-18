import assert from 'node:assert/strict';
import test from 'node:test';
import {
  MAX_PAYMENT_METHODS,
  MAX_PAYMENT_METHOD_LABEL_LENGTH,
  PAYMENT_METHOD_PRESETS,
  PAYMENT_METHOD_TYPE_PATTERN,
  normalizePaymentMethods,
  paymentMethodsFromSettings,
  paymentMethodsPayload,
  validatePaymentMethods
} from './paymentMethods.js';

// 对应 spec.md AC26：前端表单规则必须与后端一致（10 项、type 字符集、
// label 40 字符按 Unicode 字符计）。模块不存在时本文件直接报错，即失败状态。

const method = (type, label) => ({ type, label });

test('limits match the backend contract', () => {
  assert.equal(MAX_PAYMENT_METHODS, 10);
  assert.equal(MAX_PAYMENT_METHOD_LABEL_LENGTH, 40);
  assert.ok(PAYMENT_METHOD_TYPE_PATTERN.test('alipay'));
  assert.ok(PAYMENT_METHOD_TYPE_PATTERN.test('wx_pay-2'));
  assert.ok(!PAYMENT_METHOD_TYPE_PATTERN.test('ali pay'));
  assert.ok(!PAYMENT_METHOD_TYPE_PATTERN.test('支付宝'));
  assert.ok(!PAYMENT_METHOD_TYPE_PATTERN.test('a'.repeat(33)));
});

test('presets stay examples with i18n keys and safe type codes', () => {
  const types = PAYMENT_METHOD_PRESETS.map((preset) => preset.type);
  assert.ok(types.includes('alipay'));
  assert.ok(types.includes('wxpay'));
  for (const preset of PAYMENT_METHOD_PRESETS) {
    assert.ok(PAYMENT_METHOD_TYPE_PATTERN.test(preset.type), `${preset.type} 不是合法 type`);
    assert.match(preset.labelKey, /^settings\.paymentPanel\.presets\./);
    assert.equal(preset.label, undefined, '预设不应硬编码显示名');
  }
});

test('normalizePaymentMethods trims without dropping values', () => {
  assert.deepEqual(normalizePaymentMethods(null), []);
  assert.deepEqual(
    normalizePaymentMethods([{ type: ' alipay ', label: ' 支付宝 ' }]),
    [{ type: 'alipay', label: '支付宝' }]
  );
  assert.deepEqual(
    normalizePaymentMethods([{ type: undefined, label: undefined }]),
    [{ type: '', label: '' }]
  );
});

test('validatePaymentMethods accepts a valid list', () => {
  const result = validatePaymentMethods([method('alipay', '支付宝'), method('wxpay', '微信支付')]);
  assert.equal(result.valid, true);
  assert.equal(result.error, null);
});

test('validatePaymentMethods rejects the same input the backend rejects', () => {
  const cases = [
    { name: 'too many', list: Array.from({ length: 11 }, (_, i) => method(`m${i}`, '方式')), error: 'limit' },
    { name: 'duplicate', list: [method('alipay', '支付宝'), method('alipay', '重复')], error: 'duplicate' },
    { name: 'space in type', list: [method('ali pay', '支付宝')], error: 'type' },
    { name: 'angle bracket', list: [method('<script>', '支付宝')], error: 'type' },
    { name: 'type too long', list: [method('a'.repeat(33), '支付宝')], error: 'type' },
    { name: 'empty label', list: [method('alipay', '   ')], error: 'label' },
    { name: 'label too long', list: [method('alipay', '支'.repeat(41))], error: 'label' },
    { name: 'label newline', list: [method('alipay', '支付\n方式')], error: 'label' }
  ];

  for (const tc of cases) {
    const result = validatePaymentMethods(tc.list);
    assert.equal(result.valid, false, `${tc.name} 应被拒绝`);
    assert.equal(result.error, tc.error, `${tc.name} 错误类型不对`);
    assert.equal(typeof result.index, 'number', `${tc.name} 应给出出错行号`);
  }
});

test('validatePaymentMethods counts label length in characters, not bytes', () => {
  const result = validatePaymentMethods([method('alipay', '支'.repeat(40))]);
  assert.equal(result.valid, true);
});

test('paymentMethodsFromSettings tolerates missing or null payloads', () => {
  assert.deepEqual(paymentMethodsFromSettings({}), []);
  assert.deepEqual(paymentMethodsFromSettings({ payment_methods: null }), []);
  assert.deepEqual(paymentMethodsFromSettings({ payment_methods: [method('alipay', '支付宝')] }), [
    method('alipay', '支付宝')
  ]);
  assert.deepEqual(paymentMethodsFromSettings(undefined), []);
});

test('paymentMethodsPayload sends only type and label', () => {
  const payload = paymentMethodsPayload([{ type: ' alipay ', label: ' 支付宝 ', extra: 'x' }]);
  assert.deepEqual(payload, [{ type: 'alipay', label: '支付宝' }]);
});
