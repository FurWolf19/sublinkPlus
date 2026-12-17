import { BILLING_MODE_FREE, BILLING_MODE_PAID, daysToSeconds, yuanToCents } from 'utils/billing';

export function buildShareUpdateData(formData, share, subscriptionId) {
  const { price_yuan: priceYuan, duration_days: durationDays, ...rest } = formData;
  const data = { ...rest, subscription_id: subscriptionId };
  if (share) {
    data.id = share.id;
    if (data.token === share.token) delete data.token;
  }
  if (data.billing_mode === BILLING_MODE_PAID) {
    data.price_cents = yuanToCents(priceYuan) ?? 0;
    data.duration_seconds = daysToSeconds(durationDays) ?? 0;
  } else {
    data.billing_mode = BILLING_MODE_FREE;
    data.price_cents = 0;
    data.duration_seconds = 0;
  }
  return data;
}

export function getAffectedShares(mode, shares) {
  if (mode !== 'expire') return shares;
  // 付费分享的有效期由 paid_until 决定，过期批量更新不会作用于它们。
  return shares.filter((share) => share.billing_mode !== BILLING_MODE_PAID);
}

export function resolveSelectedShares(ids, shares, retainedShares = []) {
  const byId = new Map([...retainedShares, ...shares].map((share) => [share.id, share]));
  return ids.map((id) => byId.get(id)).filter(Boolean);
}

export function buildShareBatchUpdates(mode, data, ids, shares) {
  if (ids.length === 0) return [];
  if (mode === 'devices' && data.maxDevices !== undefined) {
    return [{ ids, updates: { max_devices: Number(data.maxDevices) } }];
  }
  if (mode === 'expire' && [0, 1, 2].includes(data.expireType)) {
    // 付费分享的有效期由 paid_until 决定，批量更新只作用于免费分享，避免界面显示成功但后端清空。
    const freeIds =
      shares.length === 0 ? ids : ids.filter((id) => shares.find((share) => share.id === id)?.billing_mode !== BILLING_MODE_PAID);
    if (freeIds.length === 0) return [];
    const updates = { expire_type: data.expireType };
    if (data.expireType === 1) updates.expire_days = data.expireDays;
    if (data.expireType === 2) updates.expire_at = data.expireAt;
    return [{ ids: freeIds, updates }];
  }
  if (mode === 'enabled') {
    if (data.action === 'enable' || data.action === 'disable') {
      return [{ ids, updates: { enabled: data.action === 'enable' } }];
    }
    if (data.action === 'toggle') {
      return [true, false]
        .map((enabled) => ({
          ids: ids.filter((id) => shares.some((share) => share.id === id && !!share.enabled !== enabled)),
          updates: { enabled }
        }))
        .filter((batch) => batch.ids.length > 0);
    }
  }
  return [];
}

export async function runShareBatchUpdates(batches, updateShares, fallbackError) {
  const results = [];
  for (const batch of batches) {
    try {
      const response = await updateShares(batch.ids, batch.updates);
      results.push(...(response?.results || batch.ids.map((id) => ({ id, success: true }))));
    } catch (error) {
      const response = error.response?.data;
      results.push(
        ...(response?.results || batch.ids.map((id) => ({ id, success: false, error: response?.msg || error.message || fallbackError })))
      );
    }
  }
  return results;
}
