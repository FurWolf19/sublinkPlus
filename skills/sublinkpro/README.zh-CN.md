# SublinkPlus AI 技能

[简体中文](README.zh-CN.md) | [English](README.md)

一个通过 AI 助手操作 [SublinkPlus](https://github.com/FurWolf19/sublinkPlus) 实例的技能，通过 REST API 管理代理节点、订阅和分享链接。

## 这是什么？

这是一个技能（Skill）。安装后，你无需打开 Web 管理界面，直接用自然语言对 AI 助手说话即可操作你的 SublinkPlus 实例。比如"添加这个节点"或"创建一个订阅"，AI 助手会自动调用 REST API 帮你完成。

助手会一步步带你完成任务：先查出已有的分组、订阅和节点，让你从列表里选；只询问必要的字段；写入前先确认；最后用日常语言说明结果。想了解有哪些任务，可以问“我能做些什么？”。

它采用可移植、与厂商无关的 `SKILL.md` + 助手脚本格式，任何支持技能的 AI agent 或客户端都能使用（例如 Claude Code，但不限于此）。底层只是调用 SublinkPlus 的 REST API，因此凡是能运行该助手脚本的工具都能用它。

这个技能也能部署新实例：docker、docker-compose 或一键安装脚本，支持本地或远程主机。部署完成后会引导你完成首次设置，包括修改密码和创建第一个 API Key。

除 Web 界面外，也可以用这个技能操作实例。

## 安装

### 第 0 步 —— 获取 skill

获取这个 `skills/sublinkpro/` 目录有两种方式，按你的情况任选其一：

- 从运行中的 SublinkPlus 实例下载。登录 Web 界面，点击顶部工具栏的 AI 技能包下载图标，得到 `skill-sublinkpro.zip`，解压后为 sublinkpro/ 目录。这份内置副本与服务端版本一致。
- 从 GitHub 下载。克隆或下载仓库中的 `skills/sublinkpro/` 目录，之后可以用这个技能在新主机上部署 SublinkPlus。

已经有实例时，从 Web 界面下载。还没有实例时，先从 GitHub 获取，再让技能完成部署。

### 第 1 步 —— 安装

1. **将 sublinkpro/ 复制到客户端的技能目录。** 以 Claude Code 为例，在下载包的解压目录中执行：
   ```bash
   mkdir -p ~/.claude/skills
   cp -r sublinkpro ~/.claude/skills/
   ```
   从仓库安装时，源目录改用 skills/sublinkpro。其他 Agent 使用各自的技能目录。

2. **设置环境变量：**
   ```bash
   export SUBLINK_BASE_URL=http://localhost:8000   # 你的 SublinkPlus 服务地址
   export SUBLINK_API_KEY=prefix_xxx_yyy           # 你的 API Key
   ```

3. **获取 API Key：**
   - 打开 SublinkPlus Web 界面
   - 进入 **设置 → 访问密钥（Access Keys）**
   - 点击 **创建**
   - 复制密钥（仅显示一次）

## 使用示例

用日常语言描述要做的事。助手会查出已有的分组、订阅和节点供你选择，并在写入前确认。

开场白示例：

- "我想添加一个节点"
- "添加这个节点：`vless://...`"
- "帮我新建一个订阅"
- "列出我所有的订阅"
- "创建一个分享链接"
- "导入一个机场"
- "帮我改改 'ACL4SSR' 模板，屏蔽广告"
- "显示仪表盘统计"

添加或修改节点、新建或修改订阅、导入或修改机场、创建分享、编辑模板时，助手都会先列出已有的分组、订阅和节点，收集必填信息，并在写入前确认。

## 包含内容

- **`SKILL.md`** — 技能定义（[Agent Skills](https://code.claude.com/docs/en/skills) 开放格式，任何兼容的 AI agent 均可使用）
- **`reference/api.md`** — 完整 API 参考（每个接口都标注了 curl 调用方式）
- **`reference/deploy.md`** — 部署命令目录（docker / compose / 脚本）
- **`scripts/sublink.py`** — 可选的 Python 助手脚本（处理鉴权、内容类型和错误校验），仅在已安装 Python 3 时使用

## 环境要求

- **curl**（必需）——几乎所有 macOS、Windows 10+、Linux 系统自带，是默认调用方式
- 一个运行中的 SublinkPlus 实例
- 一个 API Key（在 Web 界面创建）
- Python 3（可选，仅用标准库无需 pip 依赖）——装了才能用便利脚本 `scripts/sublink.py`，不装则用 curl

## 许可证

此 Skill 使用项目的 [MIT 许可](https://github.com/FurWolf19/sublinkPlus/blob/sublink-plus/LICENSE)。
