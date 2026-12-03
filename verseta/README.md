# Verseta plugin

Verseta's MCP server and two skills, for Claude Code and for Codex and ChatGPT.

- **Tools**: everything the portal does, at `https://mcp.verseta.ai`. Sign in once in the browser.
- **`verseta-setup`**: set Verseta up for a project end to end.
- **`verseta-operate`**: check agents and fine-tunes, change routing, add credit, manage keys and the team.

Claude Code:

```bash
claude plugin marketplace add verseta/verseta-cli
claude plugin install verseta@verseta
```

Codex:

```bash
codex plugin marketplace add verseta/verseta-cli
codex plugin add verseta@verseta
```

Without the plugin, the tools alone:

```bash
claude mcp add --transport http verseta https://mcp.verseta.ai
codex mcp add verseta --url https://mcp.verseta.ai
```
