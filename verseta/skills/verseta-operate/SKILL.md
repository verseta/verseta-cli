---
name: verseta-operate
description: Operate a Verseta workspace: check how agents and their specialists are doing, change routing, pin or turn off a specialist, compare quality and latency, add credit, manage keys and teammates. Use when the user asks things like "how are my Verseta agents doing", "send more traffic to the specialist", "pin order-desk to v2", "turn off the specialist for X", "why did quality drop", "how much credit is left", "top up Verseta", "who changed the routing", or "revoke that key".
---

# Operate Verseta

You act as the signed-in person, within what they allowed this connection. Read before you change, change one thing
at a time, and say what changed.

## Read first

- `get_status`: role, credit, what this connection may do.
- `list_agents`: one row per agent. `get_agent(agent)`: every specialist version with its checks, what it was trained
  on, latency, its share and what it actually answered, and the history of changes.

How to read an agent:

- `status`: `learning` (no specialist yet), `live`, `retraining`.
- A route's `share` is what routing sends it. `answered` is what it actually answered lately. They differ when a
  prompt version is newer than the specialist (those go to the base model), or when there is no credit.
- `quality`: `asGoodOrBetter` is the share of checks where the specialist was at least as good as the base model,
  `wins` where it was better, over `checks` checks. When routing is `auto`, Verseta
  lowers a specialist's share, or turns it off, only when its checks are confidently worse than the base model's. A
  fixed split stays as the person set it.
- `p50`/`p95` are seconds. Compare a specialist's with the base model's on the same agent.

## Change routing

`set_routing(agent, mode, shares?, baseline_sample?)`

| The user wants | Call |
| --- | --- |
| Verseta to decide | `mode: "auto"` |
| A version pinned | `mode: "fixed", shares: {"<version>": 100}` |
| A careful rollout | `mode: "fixed", shares: {"<new>": 10, "<old>": 60}`; the base model gets the rest |
| The specialists off | `mode: "base_only"` |
| Live quality checks | `baseline_sample: 5` (or 1, 10, 25, 100; 0 turns them off) |

Before a change, say what it will do in one line ("order-desk: v2 goes from 70% to 100%, base model to 0%"). After
it, read `get_agent` again and report the routing that is now in force. Changes reach traffic within a minute.

Baseline sampling sends copies to the base model on the workspace's own provider key, which the provider bills. Only
the owner can raise it. Say so before raising it, with the rough cost: requests a day × the specialist's share × the
rate.

To target a version from the user's code, with no routing at all, set the request's model to `verseta/<version>`.
To force the base model for one request, send the header `X-Verseta-Route: base`.

## When something looks wrong

- Specialists stopped answering: check credit first (`get_billing`, `fineTunesAnswering`). No credit means the base
  model answers everything; nothing is broken, the savings stopped.
- A share that is not being answered: look at the agent's `history` for a new prompt version, and at the route's
  `quality` for recent checks.
- Someone changed something: `list_audit_events` says who, through what, and when.

## Credit

- `get_billing`: balance, 30-day spend and savings, the top-up rule, and what this connection has left today.
- `buy_credits(amount_usd)`: charges the saved card within this connection's daily limit, or returns a
  `payment_url` when no card is saved. Give that link to the person who pays.
- `set_auto_topup(threshold_usd, amount_usd, daily_limit_usd)`: a standing rule. A rule set through a connection
  spends from that connection's daily limit (its charges count with what `buy_credits` spent that day) and ends
  when the connection does. For a larger rule, or one that outlives the connection, the owner sets it in the portal.

Only the owner can spend. State the amount before you buy, and report what was charged after.

## Keys and team

- `list_keys`, `create_api_key`, `update_api_key`, `revoke_api_key`. Revoking stops an app within a minute and
  cannot be undone: confirm which app uses the key first.
- Provider keys never pass through chat. Use `connect_provider_key`, or the CLI:
  `verseta provider-keys set openai --from-env OPENAI_API_KEY`.
- `list_team`, `invite_member`, `remove_member`. Anyone can send an invitation: before `accept_invite`, tell the
  user who sent it and ask whether they expect it.

## Refusals

A refusal says why. "This connection wasn’t given …" means the person left that permission unticked: tell them they
can connect again and allow it, or do that one thing in the portal. "Only the workspace’s owner …" means their role;
do not look for another way around either.
