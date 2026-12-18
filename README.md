English | [简体中文](README.zh-CN.md)

# SublinkPlus

SublinkPlus keeps proxy nodes, converts them into client subscriptions, and runs checks against them. It is a fork of [ZeroDeng01/sublinkPro](https://github.com/ZeroDeng01/sublinkPro), which builds on [sublinkX](https://github.com/gooaclok819/sublinkX) and [sublinkE](https://github.com/eun1e/sublinkE).

The backend is Go with Gin and Gorm. The admin UI is React with MUI, based on the Berry Free React admin template. The frontend is compiled into the Go binary.

## What it does

- Imports airport subscriptions from Clash/mihomo YAML, proxy link lists, and a Sub-Store sidecar. Updates run on an interval or Cron schedule; traffic usage is read from the `Subscription-Userinfo` response header.
- Tags nodes with rules over latency, speed, country, protocol, source, node name, and IP quality. Subscriptions filter by tag, country, protocol, latency, speed, fraud score, IP type, and residential attribute.
- Tests nodes in separate latency and download stages, checks IP quality, and probes unlock status for Netflix, Disney+, YouTube Premium, OpenAI, Gemini, and Claude. Detection plans can run on a schedule or after an airport update.
- Builds chain proxies with Clash `dialer-proxy`, selecting entry and landing nodes by condition.
- Shares subscriptions with expiration policies, access statistics, device limits, and QR codes. Paid sharing uses epay v2.
- Runs a SOCKS5/HTTP/Mixed proxy gateway with per-account routing policies, sticky sessions, and health-aware node selection.
- Exposes the admin UI through Cloudflare Tunnel without a public IP.
- Edits templates by hand or with AI: describe a change, review the server-built diff, accept it into the editor, then save.
- Backs up to local ZIP files, WebDAV, or S3-compatible storage, sends webhook notifications, and runs a Telegram bot.

Each feature has a guide under [docs/user/features](docs/user/features).

## Quick start

Docker Compose is the shortest path. The image is published as `njmlp/sublink-plus`, with `:latest` for stable and `:v1.0` for a fixed version.

> [!IMPORTANT]
> Runtime data lives in `./db`, `./template`, `./logs`, and `./backups`. Keep these directories when you upgrade or migrate.

Create `docker-compose.yml`:

```yaml
services:
  sublinkpro:
    image: njmlp/sublink-plus
    container_name: sublinkpro
    ports:
      - "8000:8000"
    volumes:
      - "./db:/app/db"
      - "./template:/app/template"
      - "./logs:/app/logs"
      - "./backups:/app/backups"
    restart: unless-stopped
```

Start the service:

```bash
docker compose up -d
```

Open `http://localhost:8000` and sign in with `admin` / `123456`. Change this password immediately.

SQLite is the default database. To use MySQL or PostgreSQL, set the connection through `SUBLINK_DSN`, `dsn:` in the config file, or the `--dsn` flag. Examples are in [Configuration](docs/user/configuration.md).

Two paths stay at the root even when `SUBLINK_WEB_BASE_PATH` hides the admin UI: API paths (`/api/*`) and subscription or share paths (`/c/*`). A reverse proxy must forward both.

The Docker image includes `cloudflared`. After signing in, open `User Center -> Cloudflare Tunnel`, enter the token, and start it. With auto-connect enabled, SublinkPlus starts the tunnel with the service and retries if the connector exits.

For fixed tags, the one-line installer, and upgrade steps, see the [installation guide](docs/user/installation.md).

## Migrate from SQLite to MySQL / PostgreSQL

1. Sign in to the old SQLite instance, open **System Backup** from the avatar menu, and export `backup.zip`.
2. Configure the `DSN` for MySQL or PostgreSQL in the new instance. The target database must be empty.
3. Start the new instance and open `Settings -> Data Migration`.
4. Upload the `backup.zip` from the old instance.
5. Choose whether to migrate `AccessKey` and subscription access logs, then start the migration.
6. Restart the instance manually, sign in again, and check the data.

> [!IMPORTANT]
> Use `backup.zip`. Uploading a `.db` file migrates database records only and does not restore the template directory.

> [!NOTE]
> If you migrate `AccessKey`, both instances must use the same API encryption key. Otherwise old API keys stop working.

> [!TIP]
> If the migration reports “N warnings”, open the “Database Migration” task in `Task Center` for details.

## Protocol support

Hysteria2 links accept both `hy2://` and `hysteria2://`. For userpass authentication, `hy2://user:pass@example.invalid:443` and `hy2://user%3Apass@example.invalid:443` both keep the full `user:pass` credential. Percent-encode reserved characters; URI components are decoded once, including on re-export.

| Client | Supported protocols |
|:---|:---|
| **v2ray** | base64 common format, without Clash/mihomo specific protocols such as Mieru, Snell, OpenVPN, and Sudoku |
| **URI** | Plain-text list of stored node links, one per line, built into SublinkPlus |
| **clash / mihomo** | ss, ssr, trojan, vmess, vless, hy, hy2, tuic, AnyTLS, Socks5, HTTP, HTTPS, Mieru, Snell, OpenVPN, Sudoku, [MASQUE](docs/user/features/subscription-share.md#masque-support) |
| **surge** | ss, trojan, vmess, VLESS, hy2, tuic, AnyTLS, Snell |

VLESS and Trojan REALITY `spx` / `pqv` parameters survive share links, field editing, and Clash YAML import/export (`spider-x` / `mldsa65-verify`). Xray clients use the existing `v2ray` output. Execution needs a compatible core; Surge skips settings it cannot represent. See [REALITY compatibility](docs/user/features/subscription-share.md#vless-reality-compatibility).

Mieru nodes can be imported from official standard (`mieru://`) and simple (`mierus://`) share links, or from Clash/mihomo YAML. Clash/mihomo subscriptions include Mieru nodes. See [Mieru compatibility](docs/user/features/subscription-share.md#mieru-output-notes).

Sudoku nodes can be imported from official `sudoku://` short links and Clash/mihomo YAML. Exported Sudoku nodes need a Mihomo-based client. See [Sudoku support](docs/user/features/subscription-share.md#sudoku-support).

Snell has native Clash/mihomo and Surge output. SublinkPlus stores Snell in its own editable form, `snell://server:port?psk=xxx&version=3&obfs=http&obfs-host=xxx#name`, which appears in the URI output. The v2ray output skips Snell.

OpenVPN imports and exports Mihomo/Clash `proxies:` YAML entries and stores them in an internal round-trip form, `openvpn://server:port?...#name`. This is not an official OpenVPN share-link format, and direct `.ovpn` file import is not supported. Certificate and private-key material is URL-encoded, not encrypted, so protect database access and do not share the internal link.

## Documentation

[Documentation index](docs/README.md)

- [User guide](docs/user/README.md): install, configure, and operate SublinkPlus
- [Developer guide](docs/development/README.md): run locally, test changes, contribute
- [Coding agent guide](docs/agents/README.md): implementation boundaries, rules, and skills

## Security and scope

- The default account is `admin` / `123456`. Change it after installation and enable MFA for remote access.
- SublinkPlus databases are not compatible with the upstream projects. Do not mix them.
- Backups can contain account data, access keys, node credentials, and private keys. Store remote backups on a trusted HTTPS endpoint.
- Do not use this project, or any derivative, for activity that breaks the laws of your location or the location of the users you serve. It is intended for personal development, learning, and exchange.

More detail is in the [security guidelines](docs/user/security-guidelines.md) and the [security policy](SECURITY.md).

## Contributing and license

Bug reports and pull requests go to [GitHub Issues](https://github.com/FurWolf19/sublinkPlus/issues). Read the [contribution guide](CONTRIBUTING.md) before opening a pull request.

SublinkPlus is maintained as a fork of [ZeroDeng01/sublinkPro](https://github.com/ZeroDeng01/sublinkPro) under the [MIT license](LICENSE).
