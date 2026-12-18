# SublinkPlus AI Skill

English | [简体中文](README.zh-CN.md)

A skill for operating a [SublinkPlus](https://github.com/FurWolf19/sublinkPlus) instance through an AI assistant. It manages proxy nodes, subscriptions, and share links through the REST API.

## What is this?

This skill lets you control your SublinkPlus instance by talking to an AI assistant instead of clicking through the web UI. Ask the assistant to "add this node" or "create a subscription" and it calls the API for you.

The assistant walks you through each task. It looks up existing groups, subscriptions, and nodes so you can pick from a list, asks only for the fields a request needs, confirms before it writes anything, and reports the result in plain language. To see the available tasks, ask "what can I do?".

The skill can also deploy a new instance: docker, docker-compose, or the install script, on a local or remote host. It then walks through first-run setup, including the password change and the first API key.

It is a portable, vendor-neutral skill: the `SKILL.md` + helper-script format works with any AI agent or client that supports skills (for example Claude Code, but not limited to it). Under the hood it just drives the SublinkPlus REST API, so anything that can run the helper script can use it.

## Installation

### Step 0 — Get the skill

There are two ways to obtain this `skills/sublinkpro/` directory; pick whichever fits you:

- From a running SublinkPlus instance. Sign in to the web UI and click the AI skill download icon in the top bar. You get `skill-sublinkpro.zip`; unzip it for the sublinkpro/ directory. The bundled copy matches your server version.
- From GitHub. Clone or download the `skills/sublinkpro/` directory from the repository. You can then use the skill to deploy SublinkPlus on a new host.

Use the web UI download when you already run an instance. Use GitHub when you have no instance yet, then let the skill deploy one.

### Step 1 — Install it

1. **Copy sublinkpro/ into your client's skills directory.** For Claude Code, run this from the directory where you unzipped the bundle:
   ```bash
   mkdir -p ~/.claude/skills
   cp -r sublinkpro ~/.claude/skills/
   ```
   From a repository clone, use skills/sublinkpro as the source. For other agents, use that tool's skills directory.

2. **Set environment variables:**
   ```bash
   export SUBLINK_BASE_URL=http://localhost:8000
   export SUBLINK_API_KEY=prefix_xxx_yyy
   ```

3. **Get an API key:**
   - Open SublinkPlus web UI
   - Go to **Settings → Access Keys**
   - Click **Create**
   - Copy the key (shown only once)

## Usage Examples

Describe the task in plain language. The assistant looks up existing groups, subscriptions, and nodes so you can pick from a list, and confirms before it changes anything.

- "I want to add a node"
- "Add this node: `vless://...` and name it 'HK-01'"
- "Help me build a new subscription"
- "Show me all my subscriptions"
- "Create a share link for the 'US Servers' subscription"
- "Import nodes from this airport: https://..."
- "Edit the 'ACL4SSR' template to block ads"
- "Show dashboard stats"

## What's Included

- **`SKILL.md`** — skill definition (the [Agent Skills](https://code.claude.com/docs/en/skills) open format, usable by any compatible AI agent)
- **`reference/api.md`** — Complete API reference (every endpoint with curl examples)
- **`reference/deploy.md`** — Deployment command catalog (docker / compose / script)
- **`scripts/sublink.py`** — optional Python helper that wraps auth, content-type, and error checking (used only when Python 3 is present; the API is normally called with curl)

## Requirements

- **curl** (preinstalled on almost every macOS, Windows 10+, and Linux system) — the default way the API is called
- A running SublinkPlus instance and an API key (created in the web UI)
- Python 3 is **optional** — only needed if you prefer the `scripts/sublink.py` convenience wrapper (stdlib only, no pip dependencies)

## License

This skill uses the project's [MIT license](https://github.com/FurWolf19/sublinkPlus/blob/sublink-plus/LICENSE).
