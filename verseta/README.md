# Verseta plugin

Verseta's MCP server and two skills, for Claude Code and for Codex and ChatGPT.

- **Tools**: everything the portal does, at `https://mcp.verseta.ai`. Sign in once in the browser.
- **`verseta-setup`**: set Verseta up for a project end to end.
- **`verseta-operate`**: check agents and specialists, change routing, add credit, manage keys and the team.

Run these in your project’s folder. Your browser opens once to sign in.

Claude Code:

```bash
claude plugin marketplace add verseta/verseta-cli &&
claude plugin install verseta@verseta &&
claude mcp login plugin:verseta:verseta &&
claude "Set up Verseta for this project"
```

Codex:

```bash
codex plugin marketplace add verseta/verseta-cli &&
codex plugin add verseta@verseta &&
codex mcp add verseta --url https://mcp.verseta.ai &&
codex "Set up Verseta for this project"
```

Without the plugin, the tools alone:

```bash
claude mcp add --transport http verseta https://mcp.verseta.ai --scope user && claude mcp login verseta
codex mcp add verseta --url https://mcp.verseta.ai
```

Guides: [quickstart](https://app.verseta.ai/docs/quickstart), [coding agents](https://app.verseta.ai/docs/agents), [help](https://app.verseta.ai/docs/help).
