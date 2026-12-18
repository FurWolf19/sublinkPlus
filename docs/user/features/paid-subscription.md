English | [简体中文](paid-subscription.zh-CN.md)

[Guide index](../README.md)

# Paid subscriptions with epay v2

SublinkPlus can charge for a subscription share through an external epay v2 merchant gateway. A share is either free or paid. Paid shares keep the same subscription URL and the same node output; the difference is what `/c` returns before payment, after payment, and after expiry.

This page is for the administrator of a self-hosted instance. It covers payment settings, callback URLs, order handling, and what to do when a paid link stops working.

> [!NOTE]
> This integration is not bundled with a payment processor. You need a merchant account on an epay v2 gateway that follows the protocol described below. Verify the integration with your gateway's sandbox or a minimum-amount order before you sell anything. Nothing here confirms that a specific gateway is reachable or correctly configured.

---

## How a paid link behaves

The server decides the response from the database: whether the share is enabled, its billing mode, `paid_until`, and any unpaid order. The browser, the client user agent, and query parameters never grant access.

| Share state | Browser | Proxy client (Clash, Surge, others) |
|:---|:---|:---|
| Token unknown or share deleted | 404 page | 404, no nodes |
| Share disabled | 403 page | 403, no nodes |
| Free and not expired | Subscription content | Subscription content |
| Free and expired | 403 page | 403, no nodes |
| Paid, `paid_until` in the future | Subscription content | Subscription content |
| Paid, never paid, no active pending order | 403 payment page | 403, no nodes |
| Paid, pending order with checkout started | 403 “waiting for confirmation” page | 403, no nodes |
| Paid, expired, no renewal order | 403 expired page | 403, no nodes |
| Paid, expired, renewal order open | 403 payment page, or the waiting page once checkout has started | 403, no nodes |
| Paid, unpaid, payment settings incomplete or invalid | 503 page | 503, no nodes |

Three rules matter when something is broken:

- A paid share that is still valid keeps returning nodes even when the payment settings are incomplete or the private key cannot be decrypted. A broken gateway never removes access that was already paid for.
- A paid share that has expired with no renewal order returns the 403 expired page, not 503, because there is nothing to pay until you create a renewal order.
- When a payment page would be shown but the gateway settings are unusable, the answer is 503 instead of 403. The waiting page does not read the gateway settings, so it stays 403 while the pending order is open.

When the subscription link is opened, the payment, waiting, expired, 404, and 503 pages are served with those HTTP status codes. A paid link that nobody has paid for is expected to answer `403`. Do not alert on that status for paid share URLs, and do not treat it as an outage.

---

## Configure the gateway

Open the payment settings in the admin UI. It is the only place to configure the gateway; there are no environment variables or `config.yaml` keys for these fields. The API contract is `GET` and `POST /api/v1/settings/payment` behind administrator authentication, and both are disabled in demo mode.

| Field | Meaning |
|:---|:---|
| `api_url` | Gateway API base address, including scheme and host. SublinkPlus appends `/api/pay/submit`. |
| `pid` | Merchant ID issued by the gateway. |
| `merchant_private_key` | Your RSA private key used to sign checkout requests. |
| `platform_public_key` | Gateway RSA public key used to verify callbacks. |
| `public_base_url` | Public root address of this instance, used to build callback URLs. |
| `payment_type` | Legacy single channel passed to the gateway as `type`, such as `alipay`. Used only when `payment_methods` is empty. In an API save, omit the field to keep the stored channel; send an explicit empty string to clear it. |
| `payment_methods` | Optional list of payer-selectable channels, up to 10 entries, for example `[{"type":"alipay","label":"Alipay"},{"type":"wxpay","label":"WeChat Pay"}]`. A non-empty list overrides `payment_type`. Omitting the field keeps the stored list; an explicit `[]` clears it. |

Notes on individual fields:

- **Private keys and public keys** are accepted as PEM or as bare base64 DER. The private key may be PKCS#8 or PKCS#1; the public key may be PKIX or PKCS#1. A key that cannot be parsed is rejected.
- **`public_base_url`** must be the address payers and the gateway can reach, including the scheme and host that your reverse proxy serves. A path prefix is allowed when the instance is mounted under one. A query string or fragment is rejected. A trailing slash is removed, so `https://p.example.com/` and `https://p.example.com` produce the same callback URLs.
- **`api_url`** follows the same address rules as `public_base_url`.
- **`merchant_private_key` is never returned.** The settings response contains `has_private_key` and a masked value only. Submit an empty `merchant_private_key` to keep the stored key; submit a new value to replace it.

Saving validates the whole set before writing anything: a missing field, an unparsable key, or an address that is not an absolute http/https URL returns `400` and leaves the previous settings untouched. A rejected save does not half-apply.

Each `payment_methods` entry needs a `type` matching `^[A-Za-z0-9_-]{1,32}$` and a `label` of 1–40 characters without control characters, after trimming both. More than 10 entries, duplicate types, or an invalid label return `400` and nothing is written. A stored list that cannot be parsed is treated as empty and logged as a warning; the payment page then falls back to `payment_type`.

---

## Payment method selection and orders

- With two or more configured methods, the payment page renders a required radio group with no preselection.
- With exactly one method, or only the legacy `payment_type`, the page shows that method and submits it as a hidden field.
- With no list and no legacy value, the page keeps the original “continue to payment” button and sends no `type`; the gateway decides.
- The server checks the submitted `payment_method` against the configured list before creating or reusing an order. A missing or unsupported selection returns a readable `400` page and leaves orders untouched.
- A new order records the selected channel in `payment_type`. A pending order keeps the channel it started with, and resuming payment reuses it. Selecting a different channel for an existing pending order returns `400`; the order is not switched.
- A pending order older than 24 hours is closed and a new order records the current selection.
- If an administrator removes a channel while a pending order uses it, the order keeps that channel until an administrator closes it or it expires after 24 hours. The server does not switch or close pending orders automatically.
- Notifications are still accepted when the RSA signature, merchant ID, amount, and order state match. A notification `type` that differs from the order's `payment_type` only logs a warning and still confirms payment.
- Rollback: the previous binary ignores the `payment_methods` setting and the `payment_type` order column, so switching back restores the single-channel behaviour. Existing orders are not rewritten.

---

## Callback URLs and merchant allowlists

Both callback URLs are derived from `public_base_url` on the server. Request parameters cannot override them.

| Purpose | URL |
|:---|:---|
| Asynchronous notification | `{public_base_url}/api/v1/public/payments/epay/notify` |
| Browser return | `{public_base_url}/pay/return/{out_trade_no}/{return_token}` |

Requirements for the gateway to reach you:

1. The address must be reachable from the internet. A gateway that cannot open the notification URL cannot confirm anything, and the paid link stays on the “waiting for confirmation” page.
2. Use HTTPS. Terminate TLS at your reverse proxy and keep the original `Host` and path when forwarding. Do not rewrite the path prefix that `public_base_url` includes.
3. No extra redirect. If the notification URL answers with a 301/302, the gateway follows or drops it depending on its own rules, and you will see missing payments that the payer completed.
4. If the merchant gateway has domain restrictions enabled (`pay_domain_forbid` or an equivalent “callback domain allowlist”), add the `public_base_url` host to that allowlist. Without it the gateway rejects your notification URL and payments are never confirmed, even though the payer sees a successful result.
5. When both the API and the notify endpoint are behind the same reverse proxy, allow `GET` on the notification path without authentication. It is public by design and protected by signature verification.

The notification endpoint answers the literal string `success` only after the signature, merchant ID, amount, and order state all pass and the order is committed. Every rejection answers `fail`, and the gateway retries.

---

## Encryption key and stored private key

The merchant private key is stored encrypted in the database, using the instance's local key, which defaults to the instance API encryption key.

- Choose one key source and keep it stable: the `SUBLINK_API_ENCRYPTION_KEY` environment variable, or `api_encryption_key` in `config.yaml`. The value must be at least 32 characters; a shorter value cannot encrypt the merchant key, and saving the payment settings fails. If neither source is set, SublinkPlus generates a 64-character key on first start and stores it in the database.
- Changing this key makes the stored merchant private key undecryptable. Unpaid paid links then answer `503` until you enter the private key again.
- While the stored key cannot be decrypted, saving the settings with an empty `merchant_private_key` fails with `400`. Enter the key itself, not an empty value, to recover.
- Back up the key source together with the database: the `SUBLINK_API_ENCRYPTION_KEY` environment variable, `api_encryption_key` in `config.yaml`, or the local key the instance generated and stored in the database. A database backup that does not carry that key source is incomplete for payment settings.
- After restoring, check that the restored instance still has the same effective key source. If it does not, the stored merchant private key cannot be decrypted: open the payment settings, submit the merchant private key again, and verify the flow with a minimum-amount order.
- When running several instances against one database, give every instance the same effective key source: the same `SUBLINK_API_ENCRYPTION_KEY`, the same `api_encryption_key` in `config.yaml`, or the same database-stored local key. Otherwise a merchant private key written by one instance cannot be decrypted by another, and unpaid links answer `503`.

The key is never displayed in the UI or returned by the API. Do not paste it into chat logs, issue reports, or screenshots.

---

## Orders, durations, and manual confirmation

A paid share drives one order at a time.

- **Opening the link does not create an order.** `GET` and `HEAD /c` only render the current response—subscription content when access is valid, or a payment, waiting, expired, 404, or 503 page—so link scanners and client probes cannot create orders. The payer starts the flow from the payment button: the browser posts the share token to `POST /pay/start`, which creates or reuses the pending order with the share's current price and duration as a snapshot and forwards the payer to the gateway.
- **One pending order per share.** A later payment start reuses the pending order and keeps its snapshot; a price change on the share does not change an order that already exists. Once checkout has started, reopening the link shows the waiting page instead of the gateway again, so the payer cannot be charged twice.
- **Order window is 24 hours** from creation. After that the pending order is no longer reusable. For a share that was never paid, the payment page returns; starting payment closes the old order and creates a new one at the current share price and duration. For a share that was previously paid, an expired renewal order leaves the expired page until you create another renewal order.
- **The waiting page lasts as long as the order is open.** After a payer has been sent to the gateway, reopening `/c` shows the “waiting for confirmation” page (403) instead of the payment page. It stays that way until the order is paid, closed, or its 24-hour order window expires; then the link falls back to the payment page or the expired page as described above. This page does not poll and has no usable status refresh: the payer can choose **Continue payment** to return to the gateway, or reopen the subscription link later.
- **The waiting page can resume checkout.** If the payer returns from the gateway without paying, the waiting page offers **Continue payment**. Submitting it reuses the same pending order and resubmits the gateway without rotating the return ticket: it creates no new order and does not extend access. The same return link stays valid for the current checkout and can be reopened until a new checkout starts. The page has no link back to the subscription page. Submitting it for an already paid order shows the subscription link instead of the gateway; once the 24-hour window has passed, the old order is closed and a new one is created as described above.
- **Renewal orders are created by an administrator.** Use a renewal order when a share has expired, or when you want to charge a different price or duration than the share defaults. The share must already be in paid mode; a renewal order on a free share is rejected. Creating one closes the share's other pending order, but the subscription token does not change.
- **A valid notification still confirms a closed order.** If the gateway later confirms an order that a renewal or close action already closed, that payment is applied: the order becomes paid and the share is extended by the order's duration snapshot. Check the order list before treating a closed order as abandoned.
- **Manual confirmation starts at the confirmation time.** Manual confirmation requires a note (up to 255 characters) and records the operator. `paid_until` becomes `max(now, current paid_until) + order duration`, so remaining time is extended rather than overwritten, and confirming an already paid order is refused instead of adding time twice.
- **Notifications are idempotent.** A repeated or concurrent notification for the same order returns `success` but does not extend `paid_until` again; a different `trade_no` for an already-paid order is also safe.
- **Amounts are compared as numbers** against the order snapshot: `19.900` counts as `19.90` (extra decimal digits are accepted only when they are zero), while a different amount, a wrong merchant ID, an unknown order number, or a non-success trade status changes nothing.
- **Notifications need a valid signature and timestamp.** A callback missing `timestamp`, or carrying a value that is not an integer, is rejected with `fail`. There is no freshness cutoff: a valid notification that arrives late is still applied while the order is pending or closed.
- **Browser return does not grant access.** The gateway returns the browser to the return page (`/pay/return/...`), not to the payment page. The return page only reads local order state. While the order is pending it shows the “waiting for confirmation” page and **Continue payment** form. Unlike the `/c` waiting page, this return page can refresh the payment status manually; it does not poll automatically. A payer who lands there before the notification arrives can refresh or resume without creating a second order.

Administrator order endpoints, all behind administrator authentication and disabled in demo mode:

| Action | Endpoint |
|:---|:---|
| List orders | `GET /api/v1/orders?share_id=&status=&page=&page_size=` |
| Read one order | `GET /api/v1/orders/{id}` |
| Create a renewal order | `POST /api/v1/orders/renew` |
| Confirm payment manually | `POST /api/v1/orders/{id}/mark-paid` |
| Close a pending order | `POST /api/v1/orders/{id}/close` |

Price and duration limits when you configure a paid share or a renewal order: at least 1 cent and at least 1 day; at most 100,000,000 cents (1,000,000.00) and 3,650 days.

---

## Backups, migration, and domain changes

- Back up the database together with the key source described above: the `SUBLINK_API_ENCRYPTION_KEY` environment variable, `api_encryption_key` in `config.yaml`, or the local key generated and stored in the database. A database backup alone is enough only while the restored instance still uses that same effective key.
- After restoring a backup from another instance, check the payment settings and re-enter the merchant private key if needed. Then place one small order and confirm that the notification arrives.
- After changing the domain or mount path, update `public_base_url` and the merchant callback allowlist in the same maintenance window. Callbacks sent to the old address are lost, and the affected payers stay unpaid until the gateway retries or you confirm manually.
- The payment migration adds share billing fields and fills existing shares with the free mode. It only moves forward. A database downgrade is not supported; restoring the pre-upgrade backup is the way back.

## Rolling back to a release without the paid gate

A release that predates the paid gate does not read the billing fields. It treats every share as a free share and serves nodes to anyone holding the link.

Before you start an older binary against a database that contains paid shares:

1. Disable every paid share. A disabled share answers `403` on old and new releases.
2. Keep the database as it is; the new columns are ignored by the old binary.
3. After rolling forward again, re-enable the shares and check several `paid_until` values in the order list.

---

## Troubleshooting

| Symptom | Cause | Fix |
|:---|:---|:---|
| Paid link answers `503` before payment | A required payment field is missing, the private key cannot be decrypted, a key cannot be parsed, or the share has no valid price and duration | Open the payment settings, fill the missing fields, and submit the merchant private key again; check the share's price and duration |
| Paid link works in the browser but the client gets `403` | The share was never paid, the order is still waiting, or `paid_until` has passed | Check the order list for the share; confirm the payment or create a renewal order |
| Payer reports success, link still shows “waiting for confirmation” | The waiting page does not poll; the notification may not have arrived, or the page has not been refreshed | On the gateway return page, click refresh; on the `/c` waiting page, reopen the subscription link or use Continue payment. If it still waits, check the reverse proxy for the notify path, the callback allowlist, HTTPS, and the order's amount snapshot |
| Notification arrives but the order stays pending | The signature, merchant ID, amount, `timestamp`, or trade status did not pass; the gateway retries every rejection | Compare the order snapshot with the gateway record, then confirm manually if the payment is genuine |
| Expired share shows the expired page and no payment page | No open renewal order exists | Create a renewal order, or confirm manually |
| Payment page shows an amount that no longer matches the share | The order keeps the snapshot taken when it was created | Close the pending order and start payment again; for an expired share, create a new renewal order |
| Gateway answers a redirect or a gateway error page | `api_url` points to the wrong host or path, or the gateway rejects the merchant | Verify `api_url`, then test the checkout with a minimum-amount order |
| Everything worked until the instance was moved | The API encryption key changed with the move | Restore the original key, restart, and verify; otherwise re-enter the merchant private key |
