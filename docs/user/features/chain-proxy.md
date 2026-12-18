English | [简体中文](chain-proxy.zh-CN.md)

[Guide index](../README.md)

# Chain Proxy

With proxy chaining, traffic goes through an entry proxy and then a landing proxy before it reaches the target.

---

## How it works

Traffic goes through entry node A, forwards to landing node B, then reaches the target website.

Traffic path: `Client -> entry node A -> landing node B -> target website`

---

## When to use it

| Scenario | Solution | Benefit |
|:---|:---|:---|
| Rescue blocked nodes | Your landing VPS IP is blocked and cannot connect directly | Use an airport node as the entry relay to restore VPS connectivity |
| Clean up IP reputation | Airport nodes are fast but have dirty IPs, such as frequent Google CAPTCHA | Use an airport node as entry and a VPS with a clean IP as landing |
| Improve network path | Direct route to landing node is poor, such as non CN2 routes | Use CN2 or dedicated route nodes as entry to reduce latency and packet loss |

---

## Configuration

Chain proxy is configured per subscription. The entry is a node or a policy group; landing nodes are filtered by condition.

### 1. Clash dialer-proxy

The generated Clash config includes the `dialer-proxy` field. The client core forwards the traffic, so no relay program is needed on the server.

### 2. Visual chain display

The subscription page renders each rule as a flow, so the entry and landing selection stay readable.

### 3. Entry selection

- **Specific node**: choose one exact node as the entry, such as "Hong Kong Dedicated 01".
- **Dynamic policy group**: choose a policy group, such as "Auto Select" or "Load Balance", as the entry for dynamic high availability.

### 4. Landing node conditions

Intermediate nodes and target nodes are filtered independently, so entry quality and landing quality can be controlled separately.

| Condition type | Supported fields |
|:---|:---|
| Basic fields | Node name, country, protocol, tags, latency, speed |
| IP quality fields | Fraud score, IP type, residential attribute |
| Unlock fields | Unlock Provider, unlock status, unlock keyword, unlock summary |

> [!TIP]
> `IP type` values are “native IP / broadcast IP / untested”. `Residential attribute` values are “residential IP / data center IP / untested”.
>
> Unlock status is read from backend provided status metadata. After adding an unlock checker, Provider options in chain proxy conditions update automatically.

---

## Usage tip

> [!TIP]
> Chain proxy applies during subscription generation. A rule can route every node in a subscription through another proxy, which turns a direct subscription into a relayed one.

---

## Configuration Flow

1. Open the subscription configuration page.
2. Find the “Chain Proxy” configuration area.
3. Set the entry node, supporting specific node or policy group.
4. Set landing node rules, such as matching by tag or country.
5. Save. The subscription link will include chain proxy config automatically.

> [!NOTE]
> Chain proxy rules are saved per subscription and applied during subscription generation. They are not global runtime proxy rules. Template proxy groups come from the Clash template associated with the subscription. Final generated nodes implement the chain through Clash `dialer-proxy`.

### Common examples

| Goal | Intermediate node condition | Target node condition |
|:---|:---|:---|
| Improve entry availability | Latency `< 200ms`, speed `> 5MB/s` | No limit |
| Prefer clean landing IPs | No limit | Fraud score `<= 30`, IP type `= Native IP` |
| Residential landing scenario | No limit | Residential attribute `= Residential IP` |
| Exclude nodes that need retest | IP type `!= Untested` | IP type `!= Untested` |
| Prefer OpenAI landing | No limit | Unlock Provider `= openai`, unlock status `= Available` |
| Prefer unlocked landing | No limit | Unlock status `= Available` or `= Reachable` |
