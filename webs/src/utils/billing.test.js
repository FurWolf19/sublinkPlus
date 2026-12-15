import assert from 'node:assert/strict';
import test from 'node:test';
import {
  MAX_DURATION_DAYS,
  MAX_PRICE_CENTS,
  SECONDS_PER_DAY,
  centsToYuan,
  daysToSeconds,
  getPaidAccessStatus,
  secondsToDays,
  validateShareBillingForm,
  yuanToCents
} from './billing.js';

test('yuanToCents parses at most two decimals without float drift', () => {
  assert.equal(yuanToCents('0.01'), 1);
  assert.equal(yuanToCents('1'), 100);
  assert.equal(yuanToCents('19.9'), 1990);
  assert.equal(yuanToCents('19.90'), 1990);
  assert.equal(yuanToCents(' 1000000.00 '), 100000000);
  assert.equal(yuanToCents('0.1') + yuanToCents('0.2'), 30);
});

test('yuanToCents rejects malformed or over-precise input', () => {
  assert.equal(yuanToCents(''), null);
  assert.equal(yuanToCents('1.234'), null);
  assert.equal(yuanToCents('1.'), null);
  assert.equal(yuanToCents('.5'), null);
  assert.equal(yuanToCents('-1'), null);
  assert.equal(yuanToCents('1e3'), null);
  assert.equal(yuanToCents(100), null);
});

test('centsToYuan renders two decimals and rejects invalid cents', () => {
  assert.equal(centsToYuan(1), '0.01');
  assert.equal(centsToYuan(1990), '19.90');
  assert.equal(centsToYuan(100000000), '1000000.00');
  assert.equal(centsToYuan(-1), '');
  assert.equal(centsToYuan(1.5), '');
});

test('days and seconds convert in both directions', () => {
  assert.equal(daysToSeconds('1'), SECONDS_PER_DAY);
  assert.equal(daysToSeconds(30), 30 * SECONDS_PER_DAY);
  assert.equal(secondsToDays(30 * SECONDS_PER_DAY), 30);
  assert.equal(daysToSeconds('1.5'), null);
  assert.equal(daysToSeconds(''), null);
  assert.equal(daysToSeconds('-1'), null);
});

test('free shares never require billing values', () => {
  assert.deepEqual(validateShareBillingForm({ billingMode: 'free' }), { price: null, duration: null });
});

test('paid shares require price and duration', () => {
  assert.deepEqual(validateShareBillingForm({ billingMode: 'paid' }), {
    price: 'priceRequired',
    duration: 'durationRequired'
  });
  assert.equal(validateShareBillingForm({ billingMode: 'paid', priceYuan: 'abc', durationDays: 'x' }).price, 'priceInvalid');
  assert.equal(validateShareBillingForm({ billingMode: 'paid', priceYuan: 'abc', durationDays: 'x' }).duration, 'durationInvalid');
});

test('paid share boundaries match backend constants', () => {
  assert.equal(validateShareBillingForm({ billingMode: 'paid', priceYuan: '0', durationDays: '0' }).price, 'priceMin');
  assert.equal(validateShareBillingForm({ billingMode: 'paid', priceYuan: '0', durationDays: '0' }).duration, 'durationMin');
  assert.deepEqual(
    validateShareBillingForm({
      billingMode: 'paid',
      priceYuan: centsToYuan(MAX_PRICE_CENTS),
      durationDays: String(MAX_DURATION_DAYS)
    }),
    { price: null, duration: null }
  );
  assert.equal(validateShareBillingForm({ billingMode: 'paid', priceYuan: '1000000.01', durationDays: '1' }).price, 'priceMax');
  assert.equal(
    validateShareBillingForm({ billingMode: 'paid', priceYuan: '1', durationDays: String(MAX_DURATION_DAYS + 1) }).duration,
    'durationMax'
  );
});

test('paid access status distinguishes inactive, active and expired', () => {
  const now = Date.parse('2026-01-02T00:00:00Z');
  assert.equal(getPaidAccessStatus({ billing_mode: 'free' }, now), 'free');
  assert.equal(getPaidAccessStatus({ billing_mode: 'paid' }, now), 'inactive');
  assert.equal(getPaidAccessStatus({ billing_mode: 'paid', paid_until: '2026-01-03T00:00:00Z' }, now), 'active');
  assert.equal(getPaidAccessStatus({ billing_mode: 'paid', paid_until: '2026-01-01T00:00:00Z' }, now), 'expired');
});
