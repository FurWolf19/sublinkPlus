import request from './request';

/**
 * 分页查询订单。
 * @param {object} params { share_id?, status?, page?, page_size? }
 */
export function getOrders(params = {}) {
  return request({
    url: '/v1/orders',
    method: 'get',
    params
  });
}

/**
 * 获取单个订单详情。
 * @param {number} id 订单 ID
 */
export function getOrder(id) {
  return request({
    url: `/v1/orders/${id}`,
    method: 'get'
  });
}

/**
 * 为分享创建续费订单。
 * @param {object} data { share_id, price_cents, duration_seconds, note? }
 */
export function renewOrder(data) {
  return request({
    url: '/v1/orders/renew',
    method: 'post',
    data
  });
}

/**
 * 人工确认订单到账。
 * @param {number} id 订单 ID
 * @param {string} note 备注（必填，trim 后不能为空）
 */
export function markOrderPaid(id, note = '') {
  return request({
    url: `/v1/orders/${id}/mark-paid`,
    method: 'post',
    data: { note }
  });
}

/**
 * 关闭待支付订单。
 * @param {number} id 订单 ID
 */
export function closeOrder(id) {
  return request({
    url: `/v1/orders/${id}/close`,
    method: 'post'
  });
}
