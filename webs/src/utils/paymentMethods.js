// 支付方式配置的纯逻辑，规则与后端 payment/methods.go 保持一致。

export const MAX_PAYMENT_METHODS = 10;
export const MAX_PAYMENT_METHOD_LABEL_LENGTH = 40;
export const PAYMENT_METHOD_TYPE_PATTERN = /^[A-Za-z0-9_-]{1,32}$/;
export const PAYMENT_METHOD_PRESETS = [
  { type: 'alipay', labelKey: 'settings.paymentPanel.presets.alipay' },
  { type: 'wxpay', labelKey: 'settings.paymentPanel.presets.wxpay' }
];

const CONTROL_CHAR = /[\u0000-\u001f\u007f-\u009f]/;

const asText = (value) => (typeof value === 'string' ? value.trim() : '');

export function normalizePaymentMethods(list) {
  if (!Array.isArray(list)) return [];
  return list.map((item) => ({
    type: asText(item?.type),
    label: asText(item?.label)
  }));
}

function isValidLabel(label) {
  if (CONTROL_CHAR.test(label)) return false;
  const length = Array.from(label).length;
  return length >= 1 && length <= MAX_PAYMENT_METHOD_LABEL_LENGTH;
}

export function validatePaymentMethods(list) {
  const methods = normalizePaymentMethods(list);
  if (methods.length > MAX_PAYMENT_METHODS) {
    return { valid: false, error: 'limit', index: MAX_PAYMENT_METHODS };
  }

  const seen = new Set();
  for (let index = 0; index < methods.length; index += 1) {
    const { type, label } = methods[index];
    if (!PAYMENT_METHOD_TYPE_PATTERN.test(type)) {
      return { valid: false, error: 'type', index };
    }
    if (seen.has(type)) {
      return { valid: false, error: 'duplicate', index };
    }
    seen.add(type);
    if (!isValidLabel(label)) {
      return { valid: false, error: 'label', index };
    }
  }

  return { valid: true, error: null, index: -1 };
}

export function paymentMethodsFromSettings(data) {
  return normalizePaymentMethods(data && Array.isArray(data.payment_methods) ? data.payment_methods : []);
}

export function paymentMethodsPayload(list) {
  return normalizePaymentMethods(list).map(({ type, label }) => ({ type, label }));
}
