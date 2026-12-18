[English](README.md) | 简体中文

# SublinkPlus

SublinkPlus 保存代理节点，把节点转换成客户端订阅，并对节点执行检测。它是 [ZeroDeng01/sublinkPro](https://github.com/ZeroDeng01/sublinkPro) 的 fork，上游则基于 [sublinkX](https://github.com/gooaclok819/sublinkX) 和 [sublinkE](https://github.com/eun1e/sublinkE)。

后端使用 Go、Gin 和 Gorm，管理界面使用 React 和 MUI，基于 Berry Free React 后台模板。前端编译后嵌入 Go 二进制。

## 功能

- 导入机场订阅：Clash/mihomo YAML、节点链接列表，或 Sub-Store sidecar。更新支持固定间隔或 Cron 表达式，流量用量读取 `Subscription-Userinfo` 响应头。
- 按延迟、速度、国家、协议、来源、节点名和 IP 质量给节点打标签。订阅可按标签、国家、协议、延迟、速度、欺诈评分、IP 类型和住宅属性筛选。
- 节点检测：延迟与下载速度分阶段测试，检测 IP 质量，探测 Netflix、Disney+、YouTube Premium、OpenAI、Gemini、Claude 的解锁状态。检测计划可按定时执行，或在机场更新后触发。
- 用 Clash `dialer-proxy` 构建链式代理，入口节点和落地节点都可按条件筛选。
- 订阅分享支持过期策略、访问统计、设备限额和二维码；付费分享通过易支付 v2 完成。
- 代理网关提供 SOCKS5/HTTP/Mixed 入口、按账号的选路策略、粘性会话和健康感知选路。
- 通过 Cloudflare Tunnel 暴露管理界面，服务器不需要公网 IP。
- 模板可手工编辑，也可用 AI：描述改动，审阅服务端生成的对比，接受进编辑器后再保存。
- 系统备份支持本地 ZIP、WebDAV 和 S3 兼容存储；另外提供 Webhook 通知和 Telegram 机器人。

每项功能都有对应文档，入口见 [docs/user/features](docs/user/features)。

## 快速开始

最短路径是 Docker Compose。镜像为 `njmlp/sublink-plus`，`:latest` 跟随稳定版，`:v1.0` 固定版本。

> [!IMPORTANT]
> 运行时数据保存在 `./db`、`./template`、`./logs` 和 `./backups` 中。升级或迁移时请保留这些目录。

创建 `docker-compose.yml`：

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

启动服务：

```bash
docker compose up -d
```

打开 `http://localhost:8000`，使用 `admin` / `123456` 登录，并立即修改这个密码。

数据库默认使用 SQLite。切换到 MySQL 或 PostgreSQL 时，通过 `SUBLINK_DSN`、配置文件中的 `dsn:` 或 `--dsn` 参数指定连接，示例见[配置说明](docs/user/configuration.zh-CN.md)。

即使配置了 `SUBLINK_WEB_BASE_PATH` 隐藏管理界面入口，API 路径（`/api/*`）和订阅/分享路径（`/c/*`）仍位于根路径下。反向代理需要同时转发这两类路径。

Docker 镜像内置 `cloudflared`。登录后进入 `用户中心 -> Cloudflare Tunnel` 填写 token 并启动。启用自动连接后，SublinkPlus 随服务启动 Tunnel，连接器意外退出时会重试。

固定版本、一键脚本和升级步骤见[安装部署指南](docs/user/installation.zh-CN.md)。

## 从 SQLite 迁移到 MySQL / PostgreSQL

1. 在旧的 SQLite 实例中登录后台，点击头像菜单中的**系统备份**，导出 `backup.zip`。
2. 在新实例中配置 MySQL 或 PostgreSQL 的 `DSN`，目标库必须是空库。
3. 启动新实例，进入 `设置 -> 数据迁移`。
4. 上传旧实例导出的 `backup.zip`。
5. 选择是否迁移 `AccessKey` 和订阅访问日志，然后开始迁移。
6. 手动重启实例，重新登录并检查数据。

> [!IMPORTANT]
> 请使用 `backup.zip`。直接上传 `.db` 文件只迁移数据库记录，不会恢复模板目录。

> [!NOTE]
> 如果迁移了 `AccessKey`，新旧实例必须使用相同的 API 加密密钥，否则旧 API Key 会失效。

> [!TIP]
> 迁移结束时如果提示“有 N 条警告”，到 `任务中心` 打开“数据库迁移”任务查看详情。

## 协议支持

Hysteria2 链接同时接受 `hy2://` 和 `hysteria2://`。使用 userpass 认证时，`hy2://user:pass@example.invalid:443` 和 `hy2://user%3Apass@example.invalid:443` 都会保留完整的 `user:pass`。保留字符需要百分号编码；URI 各部分只解码一次，重新导出时同样保留。

| 客户端 | 支持的协议 |
|:---|:---|
| **v2ray** | base64 通用格式，不输出 Mieru、Snell、OpenVPN、Sudoku 等 Clash/mihomo 专属协议 |
| **URI** | SublinkPlus 内置的纯文本列表，每行一个已保存的节点链接 |
| **clash / mihomo** | ss、ssr、trojan、vmess、vless、hy、hy2、tuic、AnyTLS、Socks5、HTTP、HTTPS、Mieru、Snell、OpenVPN、Sudoku、[MASQUE](docs/user/features/subscription-share.zh-CN.md#masque-支持) |
| **surge** | ss、trojan、vmess、VLESS、hy2、tuic、AnyTLS、Snell |

VLESS 和 Trojan REALITY 的 `spx` / `pqv` 参数可在分享链接、字段编辑和 Clash YAML 导入导出（`spider-x` / `mldsa65-verify`）中保留。Xray 客户端使用现有 `v2ray` 输出。实际执行需要兼容内核；Surge 会跳过无法表达的配置。参见 [REALITY 兼容说明](docs/user/features/subscription-share.zh-CN.md#vless-reality-兼容说明)。

Mieru 节点可以从官方标准链接（`mieru://`）、简单链接（`mierus://`）或 Clash/mihomo YAML 导入。Clash/mihomo 订阅会输出 Mieru 节点。参见 [Mieru 输出说明](docs/user/features/subscription-share.zh-CN.md#mieru-输出说明)。

Sudoku 节点可以从官方 `sudoku://` 短链和 Clash/mihomo YAML 导入。导出的 Sudoku 节点需要使用基于 Mihomo 的客户端。参见 [Sudoku 支持](docs/user/features/subscription-share.zh-CN.md#sudoku-支持)。

Snell 支持原生 Clash/mihomo 和 Surge 输出。SublinkPlus 使用自有的可编辑格式 `snell://server:port?psk=xxx&version=3&obfs=http&obfs-host=xxx#name`，该格式会出现在 URI 输出中；v2ray 输出会跳过 Snell。

OpenVPN 支持导入和导出 Mihomo/Clash `proxies:` YAML 节点，保存为内部往返格式 `openvpn://server:port?...#name`。这不是 OpenVPN 官方分享链接规范，也不支持直接导入 `.ovpn` 文件。证书与私钥只做 URL 编码，并未加密，请保护数据库访问权限，不要分享该内部链接。

## 文档

[文档目录](docs/README.zh-CN.md)

- [用户指南](docs/user/README.zh-CN.md)：安装、配置和使用
- [开发指南](docs/development/README.zh-CN.md)：本地开发、验证和贡献
- [编码 Agent 指南](docs/agents/README.zh-CN.md)：代码边界、规则和技能

## 安全与使用范围

- 默认账号为 `admin` / `123456`。安装后立即修改；需要远程访问时同时启用 MFA。
- SublinkPlus 的数据库与上游项目不兼容，不要混用。
- 备份可能包含账号数据、访问密钥、节点凭据和私钥。远程备份请存放在可信的 HTTPS 服务上。
- 不要使用本项目或任何衍生项目从事违反所在地或服务对象所在地法律的活动。本项目仅供个人开发和学习交流使用。

更多说明见[安全指南](docs/user/security-guidelines.zh-CN.md)和[安全政策](SECURITY.zh-CN.md)。

## 贡献与许可

问题反馈和 Pull Request 提交到 [GitHub Issues](https://github.com/FurWolf19/sublinkPlus/issues)。提交前请阅读[贡献指南](CONTRIBUTING.zh-CN.md)。

SublinkPlus 作为 [ZeroDeng01/sublinkPro](https://github.com/ZeroDeng01/sublinkPro) 的 fork 维护，采用 [MIT 许可](LICENSE)。
