# Verseta for your coding agent

Run [Verseta](https://verseta.ai) from Claude Code, Codex or a terminal: set it up for a project, see how your
agents and their specialists are doing, change routing, manage keys and keep credit funded. You sign in once in the
browser and choose what the connection may do.

## Claude Code

Run this in your project’s folder:

```bash
claude plugin marketplace add verseta/verseta-cli &&
claude plugin install verseta@verseta &&
claude mcp login plugin:verseta:verseta &&
claude "Set up Verseta for this project"
```

Your browser opens once: sign in or sign up, and choose Allow. Claude then connects your provider key, makes a Verseta
key, points your code at Verseta and sends a test request.

## Codex

Run this in your project’s folder:

```bash
codex plugin marketplace add verseta/verseta-cli &&
codex plugin add verseta@verseta &&
codex mcp add verseta --url https://mcp.verseta.ai &&
codex "Set up Verseta for this project"
```

Your browser opens once to sign in. For OpenRouter it connects the existing upstream key,
points the SDK at the workspace’s OpenRouter endpoint, and verifies a model call. Keep the full model IDs
your app already uses.

## The tools alone

The plugin adds two skills on top of Verseta's MCP server. To connect only the server:

```bash
claude mcp add --transport http verseta https://mcp.verseta.ai --scope user && claude mcp login verseta
codex mcp add verseta --url https://mcp.verseta.ai
```

In the Claude and ChatGPT apps, add `https://mcp.verseta.ai` as a custom connector.

## The CLI

macOS and Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/verseta/verseta-cli/main/install.sh | sh
```

Windows: download `verseta_windows_amd64.zip` from the [releases](https://github.com/verseta/verseta-cli/releases)
and put `verseta.exe` on your `PATH`. With Go: `go install github.com/verseta/verseta-cli/cmd/verseta@latest`.

```bash
verseta login     # opens the browser; --device on a machine without one
verseta status
verseta help
```

The CLI reads provider keys from the environment or a `.env` file and never prints them. Each connection has a daily
spending limit that you choose when you sign in, and you can end it at any time on the Connections page of the
portal or with `verseta connections revoke <id>`.

## Docs

[Quickstart](https://app.verseta.ai/docs/quickstart), [coding agents](https://app.verseta.ai/docs/agents),
[API](https://app.verseta.ai/docs/api), [help](https://app.verseta.ai/docs/help).

## What is here

- `verseta/`: the plugin (the MCP server's address and the skills `verseta-setup` and `verseta-operate`)
- `cmd/verseta/`: the CLI's source
- `install.sh`: the installer above; it checks the download against the release's checksums

This repository is published from Verseta's main repository on each release, so changes made here directly are
overwritten. Report a problem by opening an issue.
