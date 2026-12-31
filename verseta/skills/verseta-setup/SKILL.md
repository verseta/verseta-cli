---
name: verseta-setup
description: Set Verseta up for a project end to end, or finish a setup that is partly done. Use when the user asks to "set up Verseta", "add Verseta to this repo", "route our OpenAI, Anthropic, or OpenRouter calls through Verseta", "connect my OpenAI or Claude key to Verseta", "make a staging Verseta key", or when get_status shows setup steps not done.
---

# Set up Verseta for a project

The app keeps its SDK, tools, and model names. Connect its provider key to Verseta, then give the app a Verseta key and base URL. The provider answers while Verseta collects examples.

Work through these in order. Skip what `get_status` says is done. Tell the user what you are doing at each step, and
ask only where a choice is theirs.

## 1. See where things stand

Call `get_status`. It names the workspace, the role, what this connection may do, and a `setup` list with what is
missing. If the user named a workspace (`ws_…`), pass it as `workspace` to every tool, and to the CLI as
`verseta --workspace <id>` before the command; otherwise both act in the user's own. If the Verseta tools ask the user to sign in, that is expected: they sign in (or sign up) in the browser and
approve once. If there are no Verseta tools at all, nobody has signed in yet: ask the user to run
`claude mcp login plugin:verseta:verseta` (Claude Code) or `codex mcp add verseta --url https://mcp.verseta.ai`
(Codex) and start you again.

## 2. Which provider, which environments

Look at the project before asking. Find where the model client is made (`OpenAI(`, `new OpenAI(`, `Anthropic(`,
`new Anthropic(`, `base_url`, `baseURL`, `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY`, `openrouter.ai/api/v1`) and which environment files exist
(`.env`, `.env.staging`, `.env.production`, a secrets manager). That tells you the provider and the environments.
Ask the user only if the project uses several providers or you cannot tell which environments they want.

If the project makes no model calls, say so, skip step 5, and prove the setup in step 6 with one small curl request.

## 3. Connect the provider key

Never ask for the key in chat, never read it aloud, never pass it to a tool.

- **With a shell and the `verseta` CLI** (check with `verseta version`): the key is usually already in the
  environment or a dotenv file. Send it straight from there:

  ```bash
  verseta provider-keys set openai --from-env OPENAI_API_KEY
  ```

  For OpenRouter, run `verseta provider-keys set openrouter --from-env OPENROUTER_API_KEY`. One key covers the OpenRouter models the app uses. Use `anthropic` and `ANTHROPIC_API_KEY` for Anthropic. If the key lives in a dotenv file and not the shell, let
  the CLI read it from there: `verseta provider-keys set openai --from-dotenv .env` (add `:NAME` for a variable
  with another name). Do not `source` the file or `cat` it. If the CLI says "Not signed in", run `verseta login`
  (it opens the browser) and try again.
- **For a second environment**, add `--label`: `--label Staging`, `--label Prod`. A labelled key sits beside the
  default one.
- **Without a shell or the CLI**: do not install the CLI for this. Call `connect_provider_key`. Give the user its `link`; they paste the key into the
  portal. Then `list_keys` to confirm it shows as connected.

Verseta checks the key with the provider before storing it, so use the CLI error to distinguish a rejected key from a temporary provider failure.

## 4. Make the Verseta key

One Verseta key per environment, named after it, bound to that environment's provider key:

- Shell: `verseta keys create --name staging --bind openai=Staging --write-env .env.staging`. This writes
  `VERSETA_API_KEY` into the file and prints nothing secret. Leave out `--bind` to use the default provider key.
- No CLI: `create_api_key(name: "staging", bindings: {"openai": "Staging"})`. The key comes back once. Put it where
  the project keeps secrets as `VERSETA_API_KEY` and do not repeat it in your reply. Leave out `bindings` to use the
  default provider key.

Check the dotenv file is git-ignored (`git check-ignore .env.staging`). If it is not, stop and tell the user before
writing a key into it.

## 5. Point the SDK at Verseta

Change only the base URL and the key, wherever the client is made. Use the endpoints `get_status` returned
(`endpoints.openai`, `endpoints.anthropic`, or `endpoints.openrouter`); read them from configuration if the project already has a pattern for
that.

```python
client = OpenAI(base_url=os.environ["VERSETA_BASE_URL"], api_key=os.environ["VERSETA_API_KEY"])
```

```ts
const client = new Anthropic({ baseURL: process.env.VERSETA_BASE_URL, apiKey: process.env.VERSETA_API_KEY });
```

For OpenRouter, the OpenAI SDK base URL ends in `/openrouter/v1`. For the Anthropic SDK remove the final `/v1`. Keep full model IDs such as `openai/gpt-5-mini` and `anthropic/claude-sonnet-4.5`, along with existing attribution headers. Keep every other option. If the project has several clients, change the ones the
user wants routed and say which you left.

## 6. Prove it works

Send one real request the way the project does (a test, a script, a curl against the endpoint) and read the
response headers:

- `X-Verseta-Served-By: base` means Verseta passed it to the provider. That is the right answer on day one.
- `X-Verseta-Agent` is the agent Verseta matched the request to.

For a multi-model app, repeat the request with a second configured model ID. Check for a successful response and the two headers on both requests. Use `list_agents` to confirm recording.

The portal's Overview shows the agent within about a minute of its first answer, so tell the user to look there. If the
provider refused the request, read its error: a rejected or expired provider key has to be connected again (step 3).

## 7. Credit (the owner's call)

Specialists answer only while the workspace has credit. Nothing needs it on day one. If the user wants it ready:
`buy_credits(amount_usd)`. With no saved card it returns a `payment_url` for the person who pays; give them the link.
Once a card is saved, `set_auto_topup` keeps it funded.

## Finish

Say what is now true: which provider key is connected, which Verseta keys exist and where they were written, which
files you changed, and what the test request showed. Complete base-model answers become candidate examples. A specialist can serve once it passes evaluation and routing is configured. More help: https://app.verseta.ai/docs/agents
