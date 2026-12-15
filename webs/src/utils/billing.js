export const BILLING_MODE_FREE = 'free';
export const BILLING_MODE_PAID = 'paid';

// 与后端 models.MaxSharePriceCents / MinPaidDurationSeconds / MaxShareDurationSeconds 保持一致。
export const MIN_PRICE_CENTS = 1;
export const MAX_PRICE_CENTS = 100000000;
export const SECONDS_PER_DAY = 86400;
export const MIN_PAID_DURATION_DAYS = 1;
export const MAX_DURATION_DAYS = 3650;

const YUAN_PATTERN = /^(\d+)(?:\.(\d{1,2}))?$/;
const DAYS_PATTERN = /^\d+$/;

/**
 * 把元的字符串转成分，避免浮点误差。最多两位小数，非法输入返回 null。
 */
export function yuanToCents(value) {
  if (typeof value !== 'string') return null;
  const match = YUAN_PATTERN.exec(value.trim());
  if (!match) return null;
  const whole = Number(match[1]);
  const fraction = Number((match[2] || '').padEnd(2, '0'));
  const cents = whole * 100 + fraction;
  return Number.isSafeInteger(cents) ? cents : null;
}

/**
 * 把分转成保留两位小数的元字符串。非法输入返回空字符串。
 */
export function centsToYuan(cents) {
  if (!Number.isSafeInteger(cents) || cents < 0) return '';
  const whole = Math.floor(cents / 100);
  const fraction = String(cents % 100).padStart(2, '0');
  return `${whole}.${fraction}`;
}

/**
 * 把整数天转成秒，非法输入返回 null。
 */
export function daysToSeconds(value) {
  if (typeof value === 'string') {
    const trimmed = value.trim();
    if (!DAYS_PATTERN.test(trimmed)) return null;
    value = Number(trimmed);
  }
  if (!Number.isInteger(value) || value < 0) return null;
  return value * SECONDS_PER_DAY;
}

/**
 * 把秒转成天，用于展示。
 */
export function secondsToDays(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) return 0;
  return seconds / SECONDS_PER_DAY;
}

/**
 * 校验弹窗表单里的计费输入，返回字段错误码（无错误为 null）。
 * 错误码由界面映射成 i18n 文案。
 */
export function validateShareBillingForm({ billingMode, priceYuan, durationDays }) {
  if (billingMode !== BILLING_MODE_PAID) {
    return { price: null, duration: null };
  }

  let price = null;
  const priceText = String(priceYuan ?? '').trim();
  if (!priceText) {
    price = 'priceRequired';
  } else {
    const cents = yuanToCents(priceText);
    if (cents === null) {
      price = 'priceInvalid';
    } else if (cents < MIN_PRICE_CENTS) {
      price = 'priceMin';
    } else if (cents > MAX_PRICE_CENTS) {
      price = 'priceMax';
    }
  }

  let duration = null;
  const durationText = String(durationDays ?? '').trim();
  if (!durationText) {
    duration = 'durationRequired';
  } else {
    const seconds = daysToSeconds(durationText);
    if (seconds === null) {
      duration = 'durationInvalid';
    } else if (seconds < MIN_PAID_DURATION_DAYS * SECONDS_PER_DAY) {
      duration = 'durationMin';
    } else if (seconds > MAX_DURATION_DAYS * SECONDS_PER_DAY) {
      duration = 'durationMax';
    }
  }

  return { price, duration };
}

/**
 * 付费分享的访问状态：free / inactive / active / expired。
 */
export function getPaidAccessStatus(share, now = Date.now()) {
  if (!share || share.billing_mode !== BILLING_MODE_PAID) return 'free';
  if (!share.paid_until) return 'inactive';
  const paidUntil = new Date(share.paid_until).getTime();
  if (Number.isNaN(paidUntil)) return 'inactive';
  return paidUntil > now ? 'active' : 'expired';
}
