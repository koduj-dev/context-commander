# 0044. Personal agents: named tokens that act as their person

## Status

Accepted, 2026-11-30. Answers the "agent ownership" item in NEXT.md for the
common case, without letting one principal inherit another's rights.

## Context

Getting a person's own coding agent connected took four steps in three
places. A person registered a service principal in the administration,
issued it a token, looked up its principal id with `curl /v1/me` (the
directory showed a different id) and added that id to each project. The
maintainer called it "a birth just to set it up". What people asked for is
simpler: "an agent of mine that can go everywhere I can".

There were two ways to build that:

- **An agent principal that inherits its owner's rights.** NEXT.md already
  rejected this as a migration. Every agent would be as powerful as its
  creator, and removing a person from a project would not remove their
  agents, because each agent is a principal of its own.
- **A named credential of the person.** The agent *is* the person as far
  as authorization goes. It reaches exactly what they reach, through the
  same memberships and RLS, and nothing else. Removing their access removes
  its access. Revoking its token ends it. What differs is attribution.

## Decision

**A personal agent is a token with a name.** `client_credentials` gets
`agent_name` (migration 000052). Names are unique per person among active
agents, case-insensitively. `POST /v1/me/agents {name, expires_in_seconds?}`
creates one and returns its token once. `GET /v1/me/agents` lists the active
ones and `DELETE /v1/me/agents/{id}` revokes one. The interface has a
**My agents** screen that hands over the `claude mcp add` command and the
Codex configuration with the token already in them. Agents are left out of
`GET /v1/me/tokens`.

**Only a person in the interface creates one** (a browser session). A token
that could mint another token would outlive its own revocation.
*Amended 2026-12-01 after a security review:* the "browser session" test
trusts the credential's type, and two doors let a token get that type. One
was a token issued with `client_type: "session"`. The other was exchanging
an agent's token at `/v1/auth/token`. Both are closed
(`identity.ValidateClientType`, `identity.CheckSessionExchange`), and
migration 000054 revokes anything minted through them. A person's own token
can still be exchanged, and [ADR 0046](0046-only-a-sign-in-is-a-person.md)
makes such a session not count as the person.

**What it does is shown as "person · agent".** The principal stays the
person. Wherever the record keeps the credential that acted, the agent's
name goes with it:

- presence: `agent_name` over HTTP, `agent` over MCP;
- memories: `created_by_agent`, and `author_agent` over MCP;
- the change feed: `by_agent` on memories, handoffs and artifacts;
- the Claude Code inbox hook prints the pair.

**Service principals stay** for agents that belong to no one person, such as
CI or a team's scheduled agent. They are members of projects in their own
right.

## Consequences

- One step instead of four, and nothing to look up: the agent works in
  every project its person is in, including ones they join later.
- An agent cannot be narrower than its person yet. A read-only agent, or an
  agent limited to some projects, would need a scope on the credential that
  every authorization check honours. That is the next step if it is wanted.
- Plan step moves and the audit trail still name only the person. Their
  rows record the principal, and for steps not the credential. Adding the
  agent there means recording the client first.
- An installation administrator sees personal agents as tokens of their
  person (`GET /v1/installation/principals/{id}/tokens`), not in the agents
  directory, which lists service principals.
