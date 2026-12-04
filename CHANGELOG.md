# Changelog

All notable changes to Context Commander are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/), and the project uses
[semantic versioning](https://semver.org/).

## [Unreleased]

## [0.1.0-beta.10] — 2026-12-04

MCP through a reverse proxy. Every installation behind nginx, Caddy or
another proxy should upgrade: until now no MCP client could connect
through it. No migrations.

### Fixed

- **MCP works behind a reverse proxy.** The packaged server listens on
  127.0.0.1 behind a proxy that passes the public host on, and every MCP
  request through it was refused with 403 `invalid Host header`: the MCP
  library's guard against DNS rebinding took the proxied request for an
  attack. The guard is off. Every MCP request needs a bearer token, which a
  rebinding page cannot attach. Without a token the answer was 401, which
  is why this went unnoticed.

## [0.1.0-beta.9] — 2026-12-03

The lean-answers release: agents are sent what a first look needs, not
everything the server could send. No migrations.

### Changed

- **Agents get leaner answers.** Teams reported Context Commander costing
  their agents tens of thousands of tokens a session, and what an agent
  is sent stays in its context to the end of the session.
  - `context.bootstrap` lists the effective skills by name, version and
    size instead of carrying their full text. Fetch one with `skill.get`,
    or ask for all of them with `skill_content: true` (`?skill_content=true`
    over HTTP, `ccd context --skill-content`).
  - The pack's default budget is 64 KiB instead of 256 KiB. `budget` still
    asks for up to 8 MiB.
  - `memory.search` answers the best 10 hits instead of up to 100, with
    `truncated` set when there were more; `limit` asks for up to 100.
  - `memory.list` over MCP pages by 20 instead of 100.

  Measured on a project with four 30 KB skills, a 10 KB must-read file and
  150 memories, the default bootstrap went from 140 KB to 15 KB (most of it
  the must-read file), `memory.search` from 55 KB to 6 KB and `memory.list`
  from 112 KB to 23 KB.

### Upgrading

- **Scripts that read skill text from the pack** (`GET …/context` or
  `context.bootstrap`) add `skill_content=true`; without it `content` is
  absent and `size_bytes` says how big the skill is.
- Scripts that relied on 100 memories per `memory.search` or `memory.list`
  over MCP pass `limit`.

## [0.1.0-beta.8] — 2026-12-01

The passkeys release, and a security release: only a person who signed in
can approve, and a session exchanged for a token no longer passes for one.
Every installation of beta.7 or earlier should upgrade.

### Security

- **Only a sign-in passes for a person.** Approving a skill, accepting an
  idea, deciding about a decision, deleting an account or a project and
  creating a personal agent now need a session begun with a password, a
  passkey, the directory or single sign-on. A session exchanged for an
  access token (`POST /v1/auth/token`) still works for reading and editing,
  but whoever holds the token, an agent included, can make one, so it no
  longer counts as the person. The interface says when a session came from
  a token. [ADR 0046](docs/adr/0046-only-a-sign-in-is-a-person.md).
- **A first password needs the person.** `PUT /v1/me/password` on an
  account without a password used to accept any of its credentials, so an
  agent holding its token could give it a password and sign in with it. It
  now takes a session that proves a person; otherwise an administrator
  sets one, or an operator runs `ccd user set-password`.
- **An administrator's password reset, and creating an account with a
  password, need the administrator signed in**, not their token: a password
  is the power to sign in as someone.
- **A session from a token no longer accepts project invitations.** They
  wait for the person's next sign-in with a password, a passkey or single
  sign-on.
- **react-router 7.18.7** in the interface, for two advisories in the
  library (prototype pollution in its stream deserializer, and a
  denial of service in server-side rendering, which the interface does
  not use).

### Added

- **Passkeys.** Sign in with a fingerprint, face or PIN on your device
  instead of a password. Add and remove them under *Preferences*. A passkey
  session counts as the person, so it can approve. Set `CC_PUBLIC_URL` to
  the address people open to turn them on. Migration 000056.
  [ADR 0047](docs/adr/0047-passkeys.md).
- **A password reset can revoke everything.** An administrator resetting
  someone's password can also end their sessions, revoke their tokens and
  personal agents and remove their passkeys (`revoke_credentials` on
  `PUT /v1/installation/users/{id}/password`, which now answers 200 with
  how many it revoked). Keeping them stays the default. A token being
  issued at that moment is either refused or revoked with the rest.
- `GET /v1/me` says how the session began (`signed_in_with`) and whether it
  may do what only a person may (`signed_in_as_person`).

### Upgrading

- **Migrations 000055 and 000056.** Package installations apply them with
  `ccd-migrate.service` before the server starts. If you run migrations by
  hand, run `ccd migrate` with the owner's URL before starting the new
  server.
  - 000055 adds the sign-in method to sessions. Sessions that exist when it
    runs have none, so everyone signs in again before they can approve
    anything; reading and editing keep working.
  - 000056 adds the passkey tables.
- If you reach the interface only with the token `ccd bootstrap` printed,
  run `ccd user set-password` once.
- **To turn passkeys on**, set `CC_PUBLIC_URL` in `ccd.env` to the address
  people open (https, or `http://localhost`) and restart the server. Without
  it the sign-in screen offers no passkey.

## [0.1.0-beta.7] — 2026-12-01

The memories-never-disappear release, and a security release: every edit
keeps the version it replaced, every replacement says why, decisions change
only when a person accepts, and a personal agent's or a service's token
can no longer pass for a person. Every installation of beta.6 or earlier
should upgrade.

### Upgrading

- **Migrations 000053 and 000054.** Package installations apply them with
  `ccd-migrate.service` before the server starts. If you run migrations by
  hand, run `ccd migrate` with the owner's URL before starting the new
  server.
  - 000053 adds memory versions and the lineage table, backfills a lineage
    row for every memory that already had `superseded_by`, and takes the
    `DELETE` grant on `memories` from the server's role.
  - 000054 revokes every `session` credential with no expiry or one more
    than 13 hours after it was made (a sign-in lasts 12), and every `agent`
    credential that is not a personal agent. A hand-minted session with a
    shorter expiry is not caught, but it expires within 13 hours. A person
    who minted such a token by hand issues a plain token instead.
- **API changes for scripts.** `DELETE …/memories/{id}` is gone, and
  `POST …/memories/{id}/status` no longer takes `superseded_by`; use
  `POST …/memories/{id}/supersede` with a `reason`. `POST /v1/me/tokens`
  refuses `client_type` `session` and `agent`.

### Security

- **An agent's or a service's token can no longer pass for a person.** The
  checks that let only a person in the interface do something trust
  credentials of type `session`. They cover approving a skill, deleting an
  account or a project, deciding about a memory, and creating a personal
  agent.
  - `POST /v1/me/tokens` and the administrators' token endpoint accepted
    `client_type: "session"`, so any token holder, an agent included, could
    mint itself such a credential, even one that never expired. Both now
    refuse `session` and `agent`.
  - `POST /v1/auth/token` exchanged an agent's or a service principal's
    token for a real session. It now accepts only a person's own token.
  - Migration 000054 revokes such credentials (see Upgrading for exactly
    which).
  - Still open: a person's own plain token can still be exchanged for a
    session. An agent given such a token, rather than a personal agent,
    can still act as that person. Give agents personal agents, not your own
    tokens.
- **Go 1.27.4.** Releases were built with Go 1.27.0 and carried twelve
  standard-library vulnerabilities in `net/http`, HTTP/2, `crypto/tls`,
  `crypto/x509` and `net/textproto`, all reachable from the server.

### Added

- **Memories never disappear.**
  - Every edit keeps the version it replaces, with who wrote it
    (`memory.history`, `GET …/memories/{id}/versions`).
  - A replacement is recorded with a reason, who made it and when, many to
    many (`POST …/memories/{id}/supersede`).
  - `memory.lineage` and `GET …/memories/{id}/lineage` show the chain of
    what replaced what and why, both ways. The memory screen shows the chain
    and the versions.
  - A decision can be replaced only by a decision. When an agent replaces
    one, it is only proposed, and a person accepts or rejects it in the
    interface.
  - Project exports carry versions and the lineage.
  - Migration 000053. [ADR 0045](docs/adr/0045-memories-never-disappear.md).

### Changed

- **Memories can no longer be deleted**, through the interface, the API or
  the database role the server runs as. Archive one, or supersede it with a
  reason.
  - `DELETE …/memories/{id}` is gone.
  - `POST …/memories/{id}/status` no longer takes `superseded_by`.
  - A superseded memory cannot be set active again.
  - An agent can no longer rewrite a decision's title, body or kind
    (`403 needs_person`), only its labels. It proposes a new decision instead.
  - `memory.supersede` needs a `reason` with `superseded_by`.
  - Retention by age (`ccd purge`) never removes a memory that is part of a
    lineage.

## [0.1.0-beta.6] — 2026-12-01

The connect-your-agent release: a personal agent that works as you in every
project you can reach, set up in one step with the command handed over, and
named next to you in presence, on memories and in the change feed (plan step
moves and the audit trail still name only you). Plus two fixes from the
first real installation.

### Upgrading

- **Migration 000052 runs on start.** It adds a nullable column to
  `client_credentials`; existing tokens are unaffected and stay plain tokens.
- **Personal agents are not listed under Access tokens**, and
  `GET /v1/me/tokens` leaves them out; they are under *My agents* and
  `GET /v1/me/agents`.

### Added

- **Personal agents.** *My agents* creates a named token that works as you,
  in every project you can reach and nowhere else, and hands over the ready
  `claude mcp add` command and Codex configuration. What it does shows as
  "you · agent" in presence, on memories and in the change feed, and
  revoking it never touches your own access. Created only in the interface
  (`POST /v1/me/agents`). Migration 000052.
  [ADR 0044](docs/adr/0044-personal-agents.md).

### Fixed

- **The agents directory offered the wrong id to copy.** It showed the agent
  record's id, which a project's Members refuses; it now shows the principal
  id, the one Members takes.

- **The KPI rows on the dashboard and on a project's overview had no
  panels**, so the four numbers sat on the page as bare text, unlike the
  same row in the administration. Each now sits in its own panel, and the
  dashboard's row keeps the usual gap to the panels below.

### Changed

- **Development:** the compose Postgres listens on `localhost:15432`
  (`CC_DEV_PG_PORT`), leaving 5432 to a Postgres installed on the same
  machine. Update a local `CC_DATABASE_URL` that pointed at 5432.

## [0.1.0-beta.5] — 2026-11-20

The accounts-and-awareness release: passwords an administrator sets are
temporary, people can delete their accounts while their work stays, an
opt-in notice says when a newer release exists, agents hear about artifacts
and ideas others touched while they worked, a broken project manifest is
refused when it is written, and organizations register their own skill
signing keys.

### Upgrading

- **Migrations 000049–000051 run on start.** Existing passwords are not
  temporary; only passwords an administrator sets from now on are.
  Existing signing keys stay installation-wide.
- **Nothing new reaches the network by default.** The update check needs
  `--update-check` (`CC_UPDATE_CHECK=true`).
- **Writing an invalid `context/manifest.json` now fails** with `422
  invalid_content` instead of succeeding. A manifest already stored is read
  as before and, if broken, still ignored with a note in the pack.
- **`GET /v1/installation/skill-signers` lists installation keys only.**
  An organization's keys are under `/v1/organizations/{id}/skill-signers`.

### Added

- **Artifacts and ideas in "what changed".** `project.changes`,
  `GET …/changes` and the Claude Code inbox hook now also report artifacts
  someone else created or updated (by path, never content) and ideas added,
  proposed, accepted, rejected or withdrawn.
  [ADR 0033](docs/adr/0033-what-changed-while-you-worked.md).

- **Signing keys per organization.** An organization's owners and admins
  register their own skill signing keys
  (`POST /v1/organizations/{id}/skill-signers`). Such a key makes a version
  "signed" only for skills of that organization and its projects;
  installation keys still count everywhere. Migration 000051.
  [ADR 0040](docs/adr/0040-trusted-skill-packages.md).

- **A broken manifest is refused when it is written.** Writing a
  `context/manifest.json` the context pack would ignore (invalid JSON, a
  misspelled field, a wrong version, a bad entry, data after the closing
  brace) answers `422 invalid_content` over HTTP and a tool error over MCP,
  saying what is wrong, instead of leaving the next agent to find out.
  [ADR 0034](docs/adr/0034-project-manifest.md).

- **Update notice.** `ccd serve --update-check` (`CC_UPDATE_CHECK=true`)
  asks GitHub once a day whether a newer release exists, writes it to the
  log and shows installation administrators a notice with the release
  notes. `GET /v1/installation/version` reports the running and newest
  versions. Off by default: the server contacts nobody unless told to.
  [ADR 0043](docs/adr/0043-update-notice.md).

- **Deleting an account.** A person deletes their own account in
  Preferences, or an administrator deletes someone's (`DELETE /v1/me`,
  `DELETE /v1/installation/users/{id}`), confirming with the email. The email
  and name are replaced by a tombstone; memberships, the administrator role,
  password, directory links, sessions and tokens go; pending invitations to
  the address are revoked. What they wrote stays, as "Deleted user". Refused
  for the last OWNER of a project or organization and for the last
  administrator. Migration 000050.
  [ADR 0042](docs/adr/0042-deleting-a-user-account.md).

- **Passwords an administrator sets are temporary.** After signing in with
  one, the interface shows only the form to replace it, and the server
  answers every other request from that session with `403
  password_change_required` until it is changed. The person's tokens keep
  working. First-run setup and `ccd user set-password` are unaffected.
  Migration 000049. [ADR 0041](docs/adr/0041-temporary-passwords.md).

## [0.1.0-beta.4] — 2026-11-17

The operator's release: skills an installation can require to be signed or
approved, a root key that can come from a file or HashiCorp Vault, Prometheus
metrics that hold no content, retention by age that keeps everything unless
told otherwise, and an interface that loads nothing from third parties.

### Upgrading

- **Migration 000048 runs on start.** Existing skill versions stay
  `unverified`; nothing changes for them unless you turn on
  `--skills-require-trust`.
- **Nothing new is on by default.** Metrics, retention by age and the
  trusted-skills policy all need a flag; the root key keeps coming from
  `CC_ROOT_KEY` unless you set a different source (exactly one).
- **The Content-Security-Policy is stricter**: fonts and styles from the
  server's own origin only. Check the browser console after upgrading.

### Added

- **Trusted skill packages.** A skill version is trusted when it is signed
  by an Ed25519 key an installation administrator registered (checked at
  publish; `ccd skill keygen`, `ccd skill sign`, `ccd skill publish
  --sign-key`) or approved by a person allowed for its scope who did not
  publish it (**Approve this version** on the skill's page). Every read
  reports `signed`, `approved` or `unverified`. With `--skills-require-trust`
  only trusted versions install, and context packs leave out the rest.
  Migration 000048. [ADR 0040](docs/adr/0040-trusted-skill-packages.md).

- **Retention by age.** `ccd purge --memories-archived-after N
  --history-after N --audit-after N` removes archived and superseded memories,
  old conversations and old audit rows. Every rule defaults to keeping
  forever, active memories are never removed by age, and projects under
  legal hold are skipped. [ADR 0039](docs/adr/0039-retention-by-age.md).

- **Prometheus metrics, without content.** `ccd serve --metrics-addr
  127.0.0.1:9490` (or `CC_METRICS_ADDR`) serves `/metrics` on a listener of
  its own: HTTP requests and latency by route pattern, MCP tool calls by tool
  and outcome, database pool use, goroutines, heap and the build. No
  project, path, person, id or query is ever a label. Off unless set.
  [ADR 0038](docs/adr/0038-telemetry-without-content.md).

- **The root key can come from a file or from HashiCorp Vault.** Besides
  `CC_ROOT_KEY`: `CC_ROOT_KEY_FILE` (Docker and Kubernetes secrets, systemd
  credentials) or `CC_ROOT_KEY_VAULT_CIPHERTEXT`, the key encrypted by
  Vault's Transit engine and decrypted at startup with `VAULT_ADDR` and a
  token. Exactly one may be set. The fingerprint does not change with the
  source, so moving the key is not a rotation. `ccd serve` logs which source
  it used. [ADR 0037](docs/adr/0037-root-key-sources.md).

### Security

- **The web interface no longer loads anything from Google.** The Inter
  font is bundled (`@fontsource/inter`, SIL Open Font License 1.1) instead of
  fetched from Google Fonts, which told Google the address of everyone who
  opened the interface. The Content-Security-Policy now allows fonts and
  styles from the product's own origin only.

## [0.1.0-beta.3] — 2026-11-17

Projects from start to finish, and agents that hear what changed. Dashboards
for every project and across them; members whose role can change and who
can be removed; agents that learn mid-session what their colleagues did; a
manifest that says what an arriving agent must read; a project exported,
imported into another installation, deleted with a grace period, held, and
purged; a root key the server checks at startup and an operator can rotate;
messages to agents mid-work; and the material for the EU Cyber Resilience
Act.

### Upgrading

- **Migrations 000042 to 000047 run on start** (the compose `migrate`
  service, `ccd-migrate.service` in the packages). `cc_app` loses UPDATE on
  `projects`, which nothing in the application used.
- **`ccd serve` now refuses to start with the wrong `CC_ROOT_KEY`.** If it
  stops with `wrong root key`, it was already unable to read anything; start
  it with the key the data was written under (`ccd root-key check`).
- **Purging is opt-in.** Nothing is removed until an operator runs
  `ccd purge` or enables `ccd-purge.timer`.
- **The web interface sends a Content-Security-Policy.** After upgrading,
  check the browser console for violations and report any.
- To get the change feed in Claude Code, update
  `claude-code-inbox-hook.py` from `deploy/mcp-clients/` and set
  `CC_PROJECT`.

### Added

- **Project dashboards.** The home screen opens with **Projects at a
  glance**: one row per project with a progress bar (done, in progress,
  blocked, open), counts of in-progress and blocked items, who is working on
  it now, items finished per day over 14 days, what waits on you (open
  handoffs and proposals to decide), and when it last changed. A project's
  **Overview** tab is now its dashboard: four numbers (share done, in
  progress, blocked, working now), **Working now** with "Message" and
  "Message everyone", phases as progress bars with time tracked, items
  finished and time reported per day, branches and tickets in flight over
  the last week, what waits on a person (proposals, blocked steps, the
  current handoff), and recent decisions, gotchas and findings. Time and
  branches come from the usage ledger, which stays optional: without
  reported usage those panels say so, or are left out, rather than showing
  zeros. New endpoints `GET /v1/me/projects/overview` and
  `GET /v1/projects/{ns}/{slug}/plans/overview` (`?days=`, 1 to 90, default
  14) return item counts, items finished per UTC day, and the last
  activity, from plaintext statuses in one query per kind of number, without
  decrypting anything. The design kit gains `.progress`, `.bars` and
  `.legend`.
- **Backup and restore** ([docs/backup-restore.md](docs/backup-restore.md)).
  What a full restore needs (`CC_ROOT_KEY`, the database and the object
  store), why the database is dumped before storage is copied, why
  `pg_restore` must keep owners, and how to verify a restore.
  `deploy/backup/backup.sh` and `restore.sh` do it for the compose
  deployment; `restore.sh` compares the root key's fingerprint with the
  backup's and refuses a wrong key before anything is changed. A new
  integration test dumps and restores a migrated database with encrypted
  content and reads it back.
- **Messages to agents mid-work** ([ADR 0032](docs/adr/0032-agent-inbox.md)).
  A person watching the board can send a running agent a message:
  "Message" on any agent session under **Working now** (the Plans tab and
  the dashboard), or **Message everyone** working on the project. The
  message waits in that session's inbox, encrypted with the project key, at
  most 8 KiB, and expires after a day unless the sender chose otherwise.
  Agents read it with the new MCP tools `inbox.next` and `inbox.ack`, and
  every other MCP tool result carries a one-line notice while something is
  waiting. That costs one cached, indexed count and never changes the
  tool's own result. The new Claude Code hook
  `deploy/mcp-clients/claude-code-inbox-hook.py` (`PostToolUse` and
  `UserPromptSubmit`) puts messages straight into the agent's context and
  acknowledges them. It is rate limited and fails silent. Only a person
  signed in to the interface can send. A token, including an agent's, gets
  `403 needs_person`, so agents cannot instruct each other in a person's
  name. "Messages you sent" under the board shows which sessions received
  and acknowledged each message, live over the board stream. HTTP:
  `POST`/`GET /v1/projects/{ns}/{slug}/messages`, `GET /v1/me/inbox`,
  `POST /v1/me/inbox/ack`. Sends are audited (`message.send`).
  Migration 000043.
- **One-hour cache writes counted and priced apart**
  ([ADR 0031](docs/adr/0031-one-hour-cache-writes-and-ledger-retention.md)).
  Anthropic bills a one-hour cache write at 2x input and a five-minute one
  at 1.25x; until now both were one count, priced as five-minute writes.
  The Claude Code usage hook now sends `cache_write_1h_tokens`, the part of
  `cache_write_tokens` written for an hour, read from the transcript's
  `usage.cache_creation.ephemeral_1h_input_tokens`. Plan efforts, the usage
  ledger and the HTTP and MCP usage output carry it beside the four counts,
  which still add up to every token reported. A price table may give
  `cache_write_1h`; without it one-hour writes are priced at `cache_write`,
  so existing tables keep working. Migration 000042.
- **Retention for the usage ledger.** `ccd serve --usage-ledger-retention
  DAYS` (`CC_USAGE_LEDGER_RETENTION`) deletes, once an hour, ledger rows
  whose day is more than that many days before today (UTC). The default, 0,
  keeps them forever. The application role still cannot delete a ledger
  row; the purge runs through a `SECURITY DEFINER` function that deletes
  only rows older than the retention.
- **Editing memories in the interface.** A memory's detail has an Edit form
  for kind, title, body, branch, ticket and tags. It sends only the fields
  that changed, guarded by the version the form was opened at, so an agent's
  update in the meantime is a conflict rather than a silent overwrite.
- **Markdown rendering** for memory bodies, idea descriptions and a planning
  agent's proposals: headings, lists, code, quotes, tables and links. The
  source is parsed into a tree and rendered as elements, never as an HTML
  string; raw HTML stays text and only http(s) and mailto links become links.
- **A semantic search card in Administration → Overview**: the provider,
  model and the endpoint memory text is sent to, where vectors are stored,
  whether the provider answers, the last error, the queue and the memories
  still waiting.

- **Cyber Resilience Act working file.** [docs/cra/](docs/cra/README.md):
  technical documentation in the order of Annex VII, each essential
  requirement of Annex I with where it is met, vulnerability handling and
  Art. 14 reporting, a risk assessment, and a declaration-of-conformity
  template. SECURITY.md gains a coordinated disclosure policy with
  acknowledgement, fix and disclosure targets, and Dependabot now watches
  the container's base images.

- **Project deletion, legal hold and purge.** An OWNER deletes a project
  from its Settings tab, typing its path; it disappears for everyone at once
  (row-level security), and its OWNERs can restore it from the home screen
  for seven days. `ccd purge`, as `cc_owner`, then removes it for good, rows
  and stored objects, along with the versions of artifacts deleted more than
  30 days ago. `ccd project hold` places a legal hold that blocks deletion
  and every purge; `ccd project purge` removes one project at once. The
  packages ship `ccd-purge.timer`, not enabled. Migration 000047; `cc_app`
  no longer has UPDATE on `projects`.
  [ADR 0036](docs/adr/0036-project-deletion-legal-hold-and-purge.md).

- **Project import.** `ccd project import --file … --project ns/slug
  --owner email`, connected as `cc_owner`, writes an export into a new
  project under this installation's keys: new ids with every
  cross-reference rewritten, statuses and positions restored, and authors
  mapped by email (anyone unknown becomes the owner). A broken, incomplete
  or tampered archive is refused before the project is created.

- **Project export.** `GET /v1/projects/{ns}/{slug}/export` and a button on
  the project's Settings tab download the whole project as a `.tar.gz`:
  artifacts with every version, memories, phases and plans, ideas, handoffs
  and conversation history, in plaintext, plus the people they name. No
  secrets, members, audit trail, events, usage or messages. OWNER and ADMIN
  only (new capability `project.export`).
  [ADR 0035](docs/adr/0035-project-export-and-import.md).

- **Project manifest.** `context/manifest.json` tells `context.bootstrap`
  what an arriving agent must read: paths and prefixes in priority order,
  `max_bytes` to carry a long file cut rather than drop it, a `why` that
  travels with each artifact, and the pack's default budget. A manifest that
  cannot be used is reported in `budget.truncated` and the `context/`
  convention takes over. The Context tab shows each artifact's reason and
  how much of a cut one was included.
  [ADR 0034](docs/adr/0034-project-manifest.md).

- **What changed while you worked.** `project.changes` (MCP) and
  `GET /v1/projects/{ns}/{slug}/changes?since=` list what everyone else did
  on the project since a moment: memories recorded, plan steps blocked,
  finished or unblocked, and handoffs opened, newest first, at most 20,
  back at most a day. With `CC_PROJECT` set, the Claude Code inbox hook
  prints them into the agent's context between tool calls. Migration
  000046 adds the indexes the polls use.
  [ADR 0033](docs/adr/0033-what-changed-while-you-worked.md).

- **Change a member's role, remove a member, leave a project.**
  `PATCH` and `DELETE /v1/projects/{ns}/{slug}/members/{principal_id}`, MCP
  `project.set_member_role` and `project.remove_member`, and controls on the
  Members tab. ADMIN and OWNER manage members; granting, taking away or
  removing OWNER needs OWNER; any member may leave. The last OWNER can
  neither step down nor leave (409 `last_owner`), and the owners are locked
  for that check, so two owners demoting each other at once leave one.
  Removal ends access and clears the member's presence on the project; what
  they wrote stays. Both are audited (`member.role_change`,
  `member.remove`, `member.leave`). Migration 000045 grants the delete.

- **Root key check and rotation.** `ccd serve` refuses to start when
  `CC_ROOT_KEY` wraps none of the project keys, naming both fingerprints,
  instead of coming up and failing every read of encrypted content with a
  500. A database with some project keys under another key (an unfinished
  rotation) starts with a warning. `ccd root-key generate`, `check` and
  `rotate` generate a key, run the same check, and rewrap every project key
  from `CC_ROOT_KEY_PREVIOUS` to `CC_ROOT_KEY` in one transaction, as
  `cc_owner`. Migration 000044 adds `cc_root_key_refs()`, which returns only
  the fingerprints and how many project keys use each. See
  [docs/backup-restore.md](docs/backup-restore.md#rotate-the-root-key).

### Security

- **Browser hardening headers on every response.** A Content-Security-Policy
  that allows the interface only its own scripts (no inline script, no
  eval), its own styles plus the Inter webfont, and requests to its own
  origin, and forbids framing and plugins; `X-Content-Type-Options:
  nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`,
  `Cross-Origin-Opener-Policy`, a restrictive `Permissions-Policy`, and
  `Strict-Transport-Security` when `ccd serve` terminates TLS itself.

- OpenTelemetry Go 1.44.0 → 1.47.0 for GHSA-q7gw-24fr-5p69: attribute values
  made of U+FFFD runes bypassed `AttributeValueLengthLimit`. The modules are
  indirect dependencies and Context Commander sets no such limit.

### Changed

- The error for a project key wrapped under another root key now says it is
  most likely the wrong `CC_ROOT_KEY`, as after a restore with a different
  key, instead of only blaming an unfinished rotation.

## [0.1.0-beta.2] — 2026-11-13

The team release: Context Commander as an agent dashboard for a small team.
Google sign-in limited to your domains and addresses, project invitations,
memories with branch and ticket metadata and search by words or by meaning,
an idea stack for a planning agent, a usage ledger with statistics, and a
dashboard that shows who is working where and what it costs. See
[docs/team-deployment.md](docs/team-deployment.md).

### Added

- **Project invitations**
  ([ADR 0030](docs/adr/0030-project-invitations.md)). In a project's Members
  tab (or `POST /v1/projects/{ns}/{slug}/invitations`), anyone who may
  manage members invites an email address with a role. The invitation is
  accepted the next time that person signs in through the browser: on their
  first sign-in if they have no account yet. With single sign-on, an
  invitation admits its address and creates the account even when the
  sign-in rules would not. Invitations expire after 14 days and can be
  revoked.

- **Semantic search of memories.** Off by default. With an embedding
  provider configured, memories can also be found by meaning, in Czech and
  English alike. A local Ollama model (`bge-m3`) is the default provider,
  and an OpenAI-compatible API is opt-in. `memory.search` and the HTTP
  search endpoints take `mode` (`text`, `semantic`, `hybrid`; hybrid fuses
  both rankings and is the default when a provider is configured).
  `memory.related` and `GET .../memories/{id}/related` return the closest
  memories. The Memories tab gets a mode switch and a "Related memories"
  panel, both shown only when the server has it. Vectors are encrypted with
  the project key by default. Plaintext `pgvector` storage is an explicit
  opt-in with its own migration set (`ccd migrate --pgvector`). Memories are
  embedded in the background, without slowing a write, and `ccd embeddings
  reindex` backfills. `GET /v1/installation/embeddings` shows administrators
  the provider's health. Migration 000040. See
  [docs/semantic-search.md](docs/semantic-search.md) and
  [ADR 0028](docs/adr/0028-semantic-search.md).

### Security

- **Per-IP limits on the sign-in endpoints, behind a trusted proxy**
  ([ADR 0029](docs/adr/0029-trusted-proxies-and-per-ip-limits.md)).
  `--trusted-proxies` (`CC_TRUSTED_PROXIES`) names the reverse proxies whose
  `X-Forwarded-For` is believed, read from the right. Sign-in, single sign-on
  and setup are limited per client address, 60 a minute with a burst of 30 by
  default. Without trusted proxies, the proxy's loopback address is not
  limited.

- **Google sign-in checks the Workspace.** For Google's issuer, a listed
  domain now admits an account only when the ID token's `hd` claim is listed
  too. A personal Google account registered under a work address, which
  Google keeps reporting as verified after its owner leaves the Workspace, is
  no longer admitted by the domain. `--oidc-google-ignore-hosted-domain` turns
  the check off
  ([ADR 0024](docs/adr/0024-sign-in-rules-managed-by-an-administrator.md)).

- **The OIDC attempt cookie is a `__Host-` cookie, and it is signed.** A
  sibling subdomain can no longer plant an attempt, so it can no longer sign
  a victim into the attacker's account. This does not apply under
  `--insecure-allow-cleartext`, where browsers refuse the prefix. The HMAC
  uses a key derived from the root key by HKDF, for this purpose only. Each
  attempt has its own cookie (`__Host-cc_oidc_…`), so a second sign-in tab no
  longer expires the first.
  At most three attempts are kept. A tampered cookie is refused and recorded.
  Attempts in flight during the upgrade must be started again.
- **The OIDC callback defends against provider mix-up (RFC 9207).** A
  response naming another issuer is refused. A response with no `iss` is also
  refused when the provider advertises the parameter.
- **An OIDC provider whose signing keys cannot be fetched is reported as
  unavailable.** It is no longer recorded as a rejected sign-in.

### Added

- **The dashboard shows what agents are doing and what it costs.** At the
  top are this week's time present, output tokens, estimated cost (or turns,
  without a price table) and the idea proposals waiting for a decision. Below
  are the ideas waiting in every project, usage per day for the last 14 days,
  and usage per person for the last 7. Each project has a new Usage tab that
  groups the usage ledger by day, person, branch, ticket or model over 7, 30
  or 90 days. `GET /v1/me/ideas/counts` returns, in one request, what waits
  in every project's idea stack.
- **Registering an agent returns its `principal_id`**, over HTTP and MCP.
  That is the id a token and a project membership take, so it no longer has
  to be looked up separately.

- **The idea stack** (docs/adr/0026). People and agents drop ideas into a
  project; a planning agent takes them one at a time, proposes a solution
  with a draft plan, and a person accepts or rejects it. Context Commander
  still runs no agent: the stack is durable state an agent pulls from.
  - **Migration 000038** adds `ideas`. Title, body, proposal and rejection
    reason are encrypted; status, priority, order and claim metadata are
    not. RLS as every project table, no `DELETE` for `cc_app`.
  - **Claims are two-hour leases.** `claim_next` takes the highest-priority
    open idea or a lapsed claim with `FOR UPDATE SKIP LOCKED`, so two agents
    never take the same idea and a crashed agent does not hold one forever.
  - **Accepting a proposal activates its draft plan; rejecting abandons it**
    and may send the idea back to the queue with the reason. Both need a
    person signed in to the interface: an agent's token is refused
    (`needs_person`), whatever its role.
  - New capabilities `idea.read` (every role) and `idea.write` (every role
    that writes).
  - MCP: `idea.add`, `idea.list`, `idea.get`, `idea.claim_next`,
    `idea.claim`, `idea.release`, `idea.propose`. HTTP under
    `/v1/projects/{namespace}/{slug}/ideas`. `context.bootstrap` counts what
    waits on the stack.
  - An **Ideas** tab per project: quick add, proposals waiting for a
    decision, the queue with move and priority controls, what is being
    analysed, and what was decided.
  - `deploy/mcp-clients/planning-agent.md`, a ready prompt for the planning
    agent, and a section for it in `docs/AGENT-GUIDE.md`.
- **Sign-in rules, managed in the interface**
  ([ADR 0024](docs/adr/0024-sign-in-rules-managed-by-an-administrator.md)).
  Under Administration → Sign-in, an installation administrator lists the
  domains and individual addresses that may sign in through OIDC, and for
  each one the organizations a new account joins. A matching rule creates the
  account, even with `--oidc-allow-signup` off, and makes it a member of those
  organizations in the same transaction. The rules extend
  `--oidc-allowed-domains`; the first rule closes sign-in to everything not
  listed. Also over HTTP under `/v1/installation/signin-rules`.

- **Memories** ([ADR 0025](docs/adr/0025-memories.md), migration 000037):
  - A memory records a decision, finding, gotcha or status note on a
    project. It can carry the git branch, the ticket (key and URL), who
    solved it, tags, and the plan and step it came from. The title and body
    are encrypted; the metadata stays plaintext so it can be filtered.
  - MCP tools: `memory.create`, `memory.get`, `memory.update`,
    `memory.list`, `memory.search` and `memory.supersede`. Search matches
    the text together with the metadata filters, title hits first, and says
    when a limit cut the answer. Without a project it searches every
    project you can read.
  - HTTP endpoints under `/v1/projects/{ns}/{slug}/memories`, plus
    `GET /v1/me/memories/search`.
  - `context.bootstrap` lists the newest titles.
  - The interface has a **Memories** tab with filters, search and a detail
    view.
- **Usage ledger and statistics**
  ([ADR 0027](docs/adr/0027-usage-ledger-by-branch-and-ticket.md)). Time
  present and the four token counts are summed per project, UTC day, person,
  model, branch and ticket, whether or not the client is on a plan step.
  Summaries are available at `GET /v1/projects/{ns}/{slug}/usage`,
  `GET /v1/me/usage/summary` and the MCP tool `usage.summary`, priced at
  `--usage-prices` when it is set. `plan.report` takes `branch` and
  `ticket_key`. The usage hooks send the git branch of the session's working
  directory. With `CC_PROJECT` set, they also count a session that never
  reported a step, instead of dropping its tokens.

- **Install script.** `scripts/install.sh` installs the release binary on
  Linux and macOS. It checks the download against `SHA256SUMS` before writing
  anything, and verifies the cosign signature on `SHA256SUMS` when cosign is
  installed (`--require-signature` makes that mandatory). It installs into
  `/usr/local/bin`, or `~/.local/bin` without root, and never calls sudo
  itself. By default it takes the newest stable release, or the newest
  pre-release while there is no stable one. `--pre` and `--version` pick
  something else. See
  [docs/install.md](https://github.com/koduj-dev/context-commander/blob/main/docs/install.md).
- **`ccd self-update`** replaces the binary with a newer release. It picks
  and verifies the release the same way the install script does, and swaps
  the binary in with an atomic rename. `--check` only reports. It leaves a
  `ccd` installed by apt, dnf or Homebrew alone and names the command that
  upgrades it.
- **Manual pages from Homebrew and the install script.** Each release now
  ships the pages as `ccd-man.tar.gz`, covered by the signed `SHA256SUMS`.
  The Homebrew formula installs them, so `man ccd` works there as it does
  with the packages.
- **Plan search across projects.** `GET /v1/me/plans/search?q=`, and
  `plan.search` called without a `project`, search the plans of every project
  you can read plans in and name the project of each hit. The quick finder
  (Ctrl/⌘ K) shows them too and opens the plan and step that matched, even
  one the board leaves out. It covers at most 50 projects and returns at
  most 100 hits, and says when either bound cut the answer (ADR 0022).
- **Microsoft Entra ID sign-in**
  ([ADR 0023](docs/adr/0023-oidc-hardening.md)). Entra sends no
  `email_verified`. With `--oidc-entra-verified-domain`, an address is
  accepted when the token's `xms_edov` claim says the user's tenant verified
  its domain. The server refuses the switch for any issuer that is not
  Entra's. The app registration must release `xms_edov` as an optional claim.
- **[docs/oidc.md](docs/oidc.md)** explains how to configure single sign-on,
  with sections for Entra ID and Google. It includes the Google Workspace
  caveat: the domain check reads the address, not the `hd` claim.
- **Tokens per model, and a cost estimate.** Reported tokens are now kept per
  model as well as in total (migration 000035), so they can be priced.
  `POST /v1/me/usage`, `plan.report` and `plan.stop` take an optional
  `model`; reports without one count as "model not stated". Board and plan
  responses carry the breakdown (`effort.models` over HTTP, `by_model` over
  MCP). Give the server a price table with `--usage-prices FILE`
  (`CC_USAGE_PRICES`) and it adds an estimate of what the tokens would have
  cost on the API. The Plans tab shows it next to the tokens of each item,
  plan and phase. A model missing from the table shows "no price", never
  zero. The table is operator configuration; nothing is built in.
  `deploy/usage-prices.example.json` is a dated example to check against the
  vendor's current prices.
- **Codex CLI usage hook**, `deploy/mcp-clients/codex-usage-hook.py`. It reads
  the session rollout's `token_count` events and sends the deltas per model.
  It runs as a Codex `Stop` hook or as the `notify` program.
- **Reordering phases and plan steps**
  ([ADR 0022](docs/adr/0022-plans-phases-and-presence.md#reordering-2026-11-03)).
  A phase moves within its project and a step within its plan: `position`
  (1 is first, past the end is last) on `PATCH …/phases/{id}` and
  `PATCH …/plans/items/{id}`, and on the MCP `phase.update` and
  `plan.update_item` tools. The Plans tab has move up / move down buttons on
  every phase and step. Concurrent moves are serialized and leave the order
  dense; a move alone does not count as an update of the step.
- **The Plans tab and "Who is working where" update as soon as something
  changes**
  ([ADR 0022](docs/adr/0022-plans-phases-and-presence.md#push-instead-of-polling-2026-11-03)).
  New Server-Sent Events streams, `GET /v1/projects/{ns}/{slug}/plans/events`
  and `GET /v1/me/presence/events`, say "changed" and nothing else; the screen
  re-reads through the ordinary endpoint. At most four streams per credential,
  ten minutes per stream before a reconnect re-authorizes it, a heartbeat
  every 25 seconds. Where no stream can be opened the screens poll every ten
  seconds as before. **Behind a reverse proxy, turn response buffering off for
  these paths** (nginx: `proxy_buffering off`); see
  [docs/install.md](docs/install.md).

### Changed

- **`plan.search` answers `{items, truncated}`** instead of a bare list, in
  both modes, so an agent can tell a complete answer from a bounded one.
- **Migration 000034** adds `user_identities.issuer`. Each OIDC link records
  the issuer it was made under, and a sign-in through the same provider name
  from a different issuer is refused. A link made before this release adopts
  the issuer configured at its next sign-in.
- **Signing in ends the browser's previous session.** This applies to every
  method: password, LDAP, token, first-run setup and OIDC. Before, the old
  session stayed valid until it expired.
- `RedirectAuthenticator.Exchange` now takes a `directory.Callback` with the
  code and the `iss` response parameter.
- **The Claude Code usage hook sends the model and counts subagents.** It
  groups each turn's tokens by the model of each response and reads the
  subagent transcripts beside the session transcript. Its state file keeps
  the never-re-send rule across the upgrade: totals sent by the previous
  version are not sent again.

### Fixed

- **A wrong id is no longer a 500.** Adding a project member by an agent's
  own id instead of its `principal_id`, issuing or listing an admin token
  for such an id, or adding an organization member by a principal id instead
  of a user id all failed on a foreign key and answered "internal error".
  They are now a 400 (membership bodies) or a 404 (the token path), and
  adding someone who is already a member is a 409.
- Two phases created at the same moment could get the same position.
  Creating a phase now takes the same lock as moving one.

## [0.1.0-beta.1] — 2026-10-27

The first public release, and a beta. The server, MCP surface and web UI
are complete enough to run a team on, but it has not yet been run outside
the team that built it. Expect rough edges, and expect the next betas to
change things this one ships. The migrations will always carry an existing
database forward. Install it as described in
[docs/install.md](https://github.com/koduj-dev/context-commander/blob/main/docs/install.md).

### Added

- **Releases.** A `vX.Y.Z` tag builds and publishes the same set of artifacts
  as Docker Commander:
  - binaries for Linux, macOS and Windows (amd64 + arm64), with
    `SHA256SUMS`, an SPDX SBOM and a keyless cosign signature;
  - build provenance for every binary and package;
  - `.deb` and `.rpm` packages, also published to the signed APT repository
    shared with Docker Commander (`apt install ccd`). They include a manual
    page for every command (`man ccd`, `man ccd-serve`), generated from the
    commands themselves at build time so the pages match `--help`;
  - a signed multi-arch image, `ghcr.io/koduj-dev/context-commander`;
  - a Homebrew formula (`brew install koduj-dev/tap/ccd`).

  The package runs migrations in a separate `ccd-migrate.service` before
  every start. It uses the schema owner's credentials from a root-only
  file, which the server never reads (ADR 0002), so an upgrade migrates
  before the new binary serves. A pre-release tag never moves `latest`, and
  once a stable release exists it no longer reaches APT or Homebrew either.

- **Plans, phases and who is working where**
  ([ADR 0022](docs/adr/0022-plans-phases-and-presence.md)). The plan an agent
  makes for a task now has a place the whole team can see, and you can watch
  live where each agent is.
  - **Model:** a project has phases; a phase has plans; a plan has items. An
    item is a task or an operational check, and its status is open,
    in_progress, done, blocked or skipped. Anyone on the project who can write
    may change any of it.
  - **Encryption:** titles, plan text and item text are encrypted (ADR 0011).
    A plan's text and all of its items' text are one blob, so ticking an item
    re-encrypts nothing. Appends and item edits are merged on the server under
    the plan's row lock. Only rewriting a plan's own title or text takes an
    expected version.
  - **Bounded history:** text edits keep none. An item keeps its last 20 real
    status changes. Ticks write no audit or outbox rows. Effort is one
    aggregated row per item and person, and presence is one row per client.
  - **Presence:** `plan.report` is a heartbeat. Time is credited only between
    reports that arrive within 15 minutes of each other. Tokens are counted
    only when the client reports them, and are never estimated.
  - **MCP tools:** `plan.board`, `plan.create`, `plan.get`, `plan.add_items`,
    `plan.update_item`, `plan.update`, `plan.search`, `plan.report`,
    `plan.stop`, `phase.create` and `phase.update`. `context.bootstrap` gains a
    `work` section.
  - **HTTP:** `/v1/projects/{ns}/{slug}/plans/...`, `/phases/...` and
    `GET /v1/me/presence`.
  - **Search:** the text is encrypted, so search decrypts the project's plans
    and matches in Go.
  - **Quota:** plan text counts against the namespace quota.
  - **Token usage from Claude Code:** `deploy/mcp-clients/claude-code-usage-hook.py`
    is a `Stop` hook. It reads each turn's exact usage from the session transcript
    and posts it to `POST /v1/me/usage`, which credits the step the client last
    reported. Fresh input, output, cache reads and cache writes are kept apart
    (migration 000032), because they are billed differently and an agent's input
    is almost all cache. The README's steps are written so an agent can install
    the hook itself.

- **Storage quotas per user and organization**
  ([ADR 0021](docs/adr/0021-storage-quotas-per-namespace.md)).
  - `serve --storage-quota 10GB` (or `$CC_STORAGE_QUOTA`) sets the default limit per
    namespace. Without it nothing is limited, which is how it has always been.
  - An installation admin can give one namespace its own limit or no limit at all, from
    the new Administration → Storage tab or with `PUT /v1/installation/storage/{id}`.
  - A write that would go over the limit is refused with `507 storage_quota_exceeded`.
    The refusal never says how much is used, because the writer may be outside the
    organization that owns the namespace. Deletes are never refused.
  - Everyone sees their own namespace and their organizations' in Preferences
    (`GET /v1/me/storage`).
  - The database keeps the count, using triggers on artifact versions, history
    objects and skill versions (migration 000030). cc_app cannot touch the count.
  - The limit is checked in the same transaction as the insert, so concurrent writes
    cannot both fit under it. Large uploads are also checked before they reach the
    object store.
  - Deleting an artifact gives its bytes back immediately. A promoted skill takes its
    bytes with it, and a promotion is refused where they do not fit.
  - Skill versions published before this release count as zero, because only the
    object store knows their size.

- **Usage over time on the administration's Usage screen** — the last twelve
  weeks (people and agents active, handoffs created, claimed, taken over by
  another client, median time to claim, events) and the handoff loop over the
  installation's life (takeovers by another client, projects that reached one,
  median project start → first takeover, median and p90 time to claim, claim →
  close, handoffs open longer than a week). `GET /v1/installation/trends?weeks=N`
  (default 12, clamped to 1–52), installation admins only.
  - Aggregated only, as asked: two SECURITY DEFINER functions
    (`cc_installation_trends`, `cc_installation_handoff_flow`, migration
    000028) that return counts and durations, never a principal, project or
    path. A count is only as anonymous as the population is large — on a
    one-person installation "1 active person" is that person; the migration
    says so.
  - "Active" needed a fact the schema did not keep: `last_used_at` holds only
    the latest use. New `principal_activity_days` — one row per principal per
    UTC day, written best-effort beside `last_used_at`. The application role
    may insert into it and **cannot read it** (tested), so it reaches nobody
    except as a count.
  - **Kept fourteen days** (migration 000029). A finished week is first
    reduced to two numbers — people, agents — in `activity_weeks`, which names
    nobody, and only then are its days deleted, so the twelve-week table does
    not turn into weeks nobody worked. With no scheduler in the server, the
    roll-up and the delete run inside `cc_record_activity()`, on a principal's
    first request of the day; the application can no longer insert into the
    day table directly, so neither step can be skipped.
  - "Taken over by another client" means a different client credential than
    the one that created the handoff — the closest thing to "a client" the
    server can see. Whether the next agent *understood* the handoff is not
    measurable server-side, and the screen says so rather than implying it.
- **Agent names are unique per registrar**, case-insensitively (migration
  000027), as decided by the maintainer: one person cannot have two agents
  called "codex", two people can. Agents with no recorded registrar
  (registered before 000026, by `ccd installation create-service-principal`,
  or whose registrar was deleted) are outside the rule. Existing duplicates
  are renamed rather than failing the migration: the oldest keeps the name,
  later ones get their id's first eight characters appended. A clash answers
  409 "you have already registered an agent with this name".

- **Sign-in through OpenID Connect** — the second directory backend
  [ADR 0019](docs/adr/0019-browser-authentication-and-directory-identity.md)
  decided, after LDAP. Authorization code flow with PKCE and discovery, so one
  implementation covers Keycloak, Google, Entra ID, Okta, Authentik and GitLab.
  `ccd serve --oidc-issuer … --oidc-client-id … --oidc-redirect-url …` with
  the secret from `--oidc-client-secret-file` or `$CC_OIDC_CLIENT_SECRET`
  (never an argument, which `ps` shows to everyone).
  - `GET /v1/auth/oidc/{provider}/start` and `GET /v1/auth/oidc/callback`.
    The attempt's state, nonce and PKCE verifier ride in an HttpOnly cookie
    scoped to `/v1/auth/oidc` and live ten minutes. The callback clears it,
    so a browser that comes back twice starts over — but that is the
    browser's courtesy, not a guarantee; what actually stops a replay is
    that the provider redeems each code once (tested).
  - Verified: the ID token's signature, issuer, audience and expiry
    (`coreos/go-oidc`), and its **nonce**, which that library leaves to the
    caller and without which a token from another attempt would be accepted.
  - **An unverified email is refused**, not provisioned. Provisioning links to
    an existing local account by address, so accepting `email_verified: false`
    would let anyone who can type a colleague's address into their profile at
    the provider sign in as that colleague here. Entra ID does not send the
    claim at all and is refused for the same reason until there is a decision
    about trusting its addresses.
  - Discovery happens on the first sign-in, not at startup: a provider that is
    down costs that one method rather than the whole server, and a typo in a
    flag still stops the server from starting.
  - The sign-in screen shows a button per provider from `/v1/auth/methods` and
    says why a sign-in came back failed — cancelled, expired, provider
    unreachable, no address, unverified address — in all six languages. The
    provider's own error text is never shown or put in a URL.
  - **Sign-up is off by default** ([ADR 0020](docs/adr/0020-oidc-sign-up-is-off-by-default.md)).
    Without `--oidc-allow-signup`, OIDC reaches only accounts that exist —
    already linked, or created by an administrator under the same address —
    and anyone else is told an administrator has to create their account,
    with nothing written. Pointed at Google, the alternative was open
    registration for everyone with a Google account. `--oidc-allowed-domains`
    limits sign-in to verified addresses in the listed domains, on every
    sign-in, exact match.
  - **Hardened after an independent review**, before any release:
    - The issuer and the redirect must be **https** unless they are on
      loopback. Plain http to the issuer let anyone on the path serve their
      own signing keys, mint a token for any verified address, and through
      link-by-email sign in as any local account.
    - A failed discovery is remembered for five seconds, and `/start` passes
      the same in-flight gate as the callback: during an outage, anonymous
      starts no longer queue behind the discovery lock for a full timeout
      each and make their own outbound request.
    - `?sign_in_error=toString` (or `constructor`, `__proto__`) crashed the
      sign-in screen — an inherited property was taken for a message key.
      Own keys only, tested with each of those names.
    - LDAP and OIDC under the same `--*-name` are refused at startup; the
      name is half of the identity key.
    - The unverified address is no longer written to the log, only the
      subject; a provider-supplied `error` is truncated before logging.
  - Tested against a real Keycloak (`deploy/oidc/`), with a new seeded user
    `erin` whose address is unverified. Rejection tests assert *where* the
    refusal came from — a wrong nonce must be refused by our check, a wrong
    PKCE verifier and a reused code by the provider — because a test that
    only expects "some error" passes for the wrong reason just as happily.

- **An administrator can give a new account a password.** Creating a user and
  having no way to let anyone into it was a hole in the sign-in work that
  preceded it: the first-run setup code is gone once the installation has a
  user, `ccd user set-password` needs a shell on the server, and handing over a
  personal access token makes the new person inherit a credential the
  administrator also holds.
  - Optional `password` on `POST /v1/installation/users`, set in the **same
    transaction** as the user and its principal. Create-then-set in two calls
    could leave someone who cannot sign in and a screen that said they could,
    and the person it was created for would be the one to find out.
  - `PUT /v1/installation/users/{id}/password` for an account that already
    exists — including one provisioned from a directory, which is how someone
    gets a local password as a fallback for the day LDAP is down.
  - Both require `CapCredentialManage` on top of `CapUserCreate`. Setting
    someone's password is the power to sign in as them, which is exactly what
    issuing them a token already was, so this widens nothing — it is written
    down because "may create accounts" and "may become any account" are not
    the same permission the day a narrower role exists.
  - Deliberately not on MCP. A model creating accounts that can immediately be
    signed in to is a larger decision than adding a field.

### Changed

- **The dashboard asks once instead of once per project.** It called
  `handoffs/current` for every membership — N requests to answer one question,
  and a person in thirty projects paid thirty round trips to be told about
  one. `GET /me/handoffs` had existed since 2026-09-24 and nothing used it.
  - The row carries a project *path* and no name, because a cross-project read
    has no business joining a table it does not need; the name comes from
    `/me/projects`, which the screen loads anyway for the panel beside it. A
    row whose project is not in that list yet is still shown with its path:
    the two reads are not one transaction, and hiding work that is waiting on
    someone is the worse failure.
  - A DOM test counts the requests. The screen looks identical either way, so
    nothing else would notice the loop creeping back.

- **Signing in against an LDAP directory.** The second half of
  [ADR 0019](docs/adr/0019-browser-authentication-and-directory-identity.md),
  and the deployment the maintainer actually describes: a company installs
  this and hands out access through its own directory.
  - **Two binds, not one.** A service account searches for the entry, then a
    *separate* connection binds as that entry with the presented password.
    Searching as the person would mean already knowing their DN, and guessing
    it by pattern breaks the first time a directory keeps people in more than
    one place — which every real directory eventually does. The second
    connection is separate so the service account's is never left bound as
    somebody.
  - **An empty password is refused before anything reaches the network.** An
    LDAP simple bind with no password is not a failed login, it is an
    *unauthenticated bind*. `go-ldap` happens to refuse one too, so this is
    not the only thing in the way — it is here because the caller must see a
    credential failure rather than a transport error, and because a security
    property should not rest on a library keeping a behaviour it never
    promised.
  - **The identifier is escaped before it reaches the filter**
    (`ldap.EscapeFilter`), and the search demands exactly one entry. Measured:
    without the escaping, an identifier of `*` comes back as "matched more
    than one entry" rather than as a bypass — two independent reasons it
    cannot work, which is the point.
  - **A directory fault is never reported as a wrong password.** A server that
    is down, a service account with the wrong password, a filter that matches
    two people: each answers with its own status and message. Telling someone
    their password is wrong when the directory is unreachable sends them to
    reset a password that was never the problem, and hides an outage behind a
    help-desk ticket. A failed *bind* still reads exactly like a failed local
    password, because that one is about them.
  - **Local passwords are tried first.** An explicitly set local password is a
    deliberate act by someone with access to this installation and is not
    silently overridden by whatever a directory says. An installation that
    wants directory-only sign-in sets no local passwords.
  - **Provisioning keys on the directory's own subject**, never the email: an
    address is a label a person can change and an administrator can reassign,
    and keying on it is how one person inherits another's projects. On first
    sign-in, an existing local account holding that address is *linked* rather
    than refused — without that, every pre-created account and everyone who
    had a local password before the directory was configured would be locked
    out. The risk that implies is written down in
    `identity.ProvisionDirectoryUser`.
  - **An entry with no email is refused with something an administrator can
    act on.** `users.email` is NOT NULL and the whole interface names people
    by it; synthesising `uid@directory.local` would put an address into the
    product that belongs to nobody.
  - **Nothing about authorization comes from the directory.** A successful
    bind proves who someone is, not what they may do. There is a test that
    counts the admin grants and project memberships a provisioned user
    receives, and asserts it is none.
  - `deploy/ldap/` seeds a disposable slapd with the cases that actually break
    code — a person with no `mail` attribute, a person whose address is
    recorded in a different case than anyone types — and the package's
    integration tests bring up the same seed themselves. `--profile ldap` runs
    it beside Postgres for working by hand.

- **Signing in to the web interface without a shell on the server.** A fresh
  installation could not be opened: the only sign-in was "paste a PAT", and
  the only way to get a PAT was `ccd token create` on the machine running the
  server. The documented first step of a self-hosted product was therefore
  "get a shell on the host" — the front door locked from the inside.
  [ADR 0019](docs/adr/0019-browser-authentication-and-directory-identity.md)
  decides the whole shape; this is its local half.
  - **First run happens in the browser.** When `users` is empty, `ccd serve`
    mints a one-time setup code, holds it **in memory only** and prints it to
    its log; `POST /v1/setup` spends it once to create the first user, its
    principal, its password and its installation-admin grant in one
    transaction, and signs them in. In memory rather than in a table because
    a code in the database survives a restart, appears in every backup and
    outlives its purpose. What it assumes, said plainly: whoever can read the
    log of a freshly installed instance is already trusted with it.
  - **A browser session is a `client_credentials` row**, `client_type =
    'session'` with an expiry. It is generated, verified, revoked and
    rate-limited by the code that already does all four for PATs — no second
    verification path, and no second place for an "is this still valid" bug
    to live. `GET /v1/me/sessions` shows where an account is signed in and
    ending one makes its cookie stop working immediately, wherever it is.
  - **The token lives in an HttpOnly cookie, and the browser stores nothing.**
    The UI used to keep the pasted PAT in `localStorage` and attach it to
    every request, so one XSS lifted a long-lived and often non-expiring
    credential whose owner had no way to notice. A PAT is now a way to sign
    *in*: posted once to `/v1/auth/token`, exchanged for a 12-hour session,
    and forgotten. CSRF is closed by requiring `X-Requested-With: cc-web` on
    any cookie-authenticated request — a header a cross-site form cannot set
    and a cross-origin fetch cannot get past the preflight, since the SPA is
    served from the same origin as the API by the same binary.
  - **Passwords are argon2id** (m=64 MiB, t=3, p=4) in PHC format, so the
    cost parameters travel with the hash and raising them later is a re-hash
    on next login rather than a migration. `VerifyPassword` computes with the
    parameters recorded in the *stored* hash, not the package constants, or
    raising the cost would lock every existing user out. The opposite choice
    from PATs' SHA-256, and both are right: a 256-bit random secret does not
    need a slow hash, and a human-chosen password needs nothing else.
  - **Two new limits, because the old ones could not see this.** A failed
    guess belongs to no credential, so the per-credential bucket never sees a
    brute-force attempt: sign-ins are limited per identifier, case- and
    whitespace-insensitively, so trying `ALICE@` is not a fresh allowance.
    And argon2id's 64 MiB per verification is itself an amplifier — 64
    concurrent attempts would reserve 4 GiB — so verifications in flight are
    bounded separately and much lower (`--max-concurrent-password-hash`,
    default 4).
  - **Every sign-in failure reads the same and costs the same.** No such
    email, no local password, wrong password and a user with no principal all
    return one error, and the paths with no stored hash still spend a
    verification against a decoy. Without that the response time answers "is
    there an account here?" to anyone who asks.
  - **`GET /v1/auth/methods`** tells the sign-in screen what the server
    offers, so it renders those and nothing else. That is the UI's standing
    rule — never offer a control for a capability the backend lacks — applied
    to the one screen that was breaking it by explaining a CLI command.
  - **`ccd user set-password`** is the way back in when nobody can sign in:
    the setup code only exists while there are no users, so once there is one
    and that password is lost, this command and direct SQL are the only
    remaining doors. The password is read from stdin, never a flag, because
    an argument lands in shell history and in every `ps`.
  - Email is now matched case-insensitively (`migrations/000025` adds a
    unique index on `lower(email)`). It had always been exact-match, which
    was invisible while only an operator typed an address and is a defect on
    a login form: someone whose row says `filip@…` and who types `Filip@…`
    was told their credentials were wrong, and no correct password helped.

- **`GET /v1/skills/{skillID}`**, MCP `skill.info` — reading one skill by id.
  Every caller holding an id (a binding from `skill.list_effective`, an
  install, a link someone pasted) could learn the skill's name and scope only
  by paging the catalogue and matching. That is a scan standing in for a
  lookup, and it quietly returns nothing once the match falls past the page
  asked for. Visibility stays RLS's decision, so a skill the caller may not
  see is not found rather than refused — "it exists but not for you" leaks
  that it exists (docs/adr/0018).

- **`GET /v1/me/handoffs`**, MCP `handoff.waiting` — "is anything waiting on
  me", across every project, in one request. The only way to ask was
  `handoffs/current` once per membership, which is the shape that stops
  working long before it stops being tempting. One row per project — the same
  handoff `Current` returns for it — carrying the project path and the
  summary, because "there is work in 3f2a…" sends the reader off to find out
  which project that is.
  - Scoped twice on purpose: RLS removes projects the caller is not in, and
    `RoleCan(role, CapHandoffRead)` removes rows their role does not permit.
    Every project role holds that capability today, so the second filter
    changes nothing — which is why it is written down rather than left
    implied. A role that loses it later must not start leaking through a
    query that only ever asked the database "are you a member".

- **A web interface, rebuilt from nothing.** The previous `web/` was deleted
  whole rather than reworked — nothing adapted, nothing migrated — because
  the thing it needed most was a decision made before the first line:
  internationalisation is in from that first commit, not retrofitted later.
  React 19 and Vite, no CSS framework, no i18n library.
  - **What it covers.** Sign-in; a dashboard that answers "is anything
    waiting on you"; projects, with creation; and per project the context
    pack, artifacts, skills, policies, secrets, members, conversations,
    activity and settings. Plus the skill registry with publishing and a
    per-skill detail, organizations, administration and personal access
    tokens.
  - **The Context tab is the one worth naming.** It renders the same
    assembled pack MCP returns, including the budget report — what did not
    fit is named, with its size and the reason, rather than silently
    dropped. The limit can be changed and the pack reassembled, so "what
    would an agent see with a smaller budget" is answered by the server
    instead of guessed at in the browser. This is NEXT.md Phase 2's
    "why does this context pack contain exactly these items?".
  - **Artifacts are editable, and a save names the version it started
    from.** A write that lands after someone else's is refused rather than
    applied, and the screen says what that means: their work still exists,
    yours is not lost, it has to be merged. Rendering that refusal as a
    generic failure was the easy mistake and the expensive one.
  - **Per-reader localisation, separate from language.** Date order, 12/24
    hour, time zone, UTC alongside, GB versus GiB — each with a live
    preview of what it produces. Everything formats from raw values through
    `Intl`; the server keeps sending RFC3339 and integer bytes, because its
    other reader is a model and does not need it pretty.
  - **English is the source language**, with German and Spanish complete.
    `npm run i18n:check` fails on a dropped or invented placeholder, an
    orphaned key, and a plural with no `other` form; it reports keys nothing
    renders rather than failing, since a key can legitimately be built at
    runtime.
  - **The design system is checked, not trusted.**
    `web/scripts/check-design-sync.mjs` fails when a component exists in
    `docs/mockups/assets/mockup.css` and not in the app, when either
    stylesheet contains a hex colour (colour comes from `docs/brand`), when
    a screen uses a class nothing defines, or when a component styles itself
    inline. Two files describing one design will drift; this is the thing
    that notices.
  - **What it deliberately does not offer**, because the API has no write
    for it: removing a project member, changing a role, renaming or deleting
    a project, changing visibility, revoking installation admin. Each says
    so on the screen rather than showing a control that would fail.

- **An identity directory — `GET /v1/installation/users` and
  `/v1/installation/service-principals`.** Creating a user and a service
  principal was already possible; enumerating them was not. Every surface
  that needed to name a person could therefore only ask for a UUID the
  caller had no way to obtain, which was the single largest usability defect
  in the product and a server gap rather than an interface one. Both are
  paginated and admin-gated on `CapAdminRead` — who exists on an
  installation is not something every credential should enumerate.
  - **Each row carries both ids.** `id` is what an organization membership
    names; `principal_id` is what a project membership, a token and an audit
    row name (docs/adr/0006). They are different ids for one identity and
    confusing them produces a foreign-key error no reader can act on, so
    they travel together rather than leaving each caller to resolve the
    second.
  - **`GET /v1/organizations/{id}/members` now joins the user row**, so it
    answers with a person. A list of UUIDs answers "who is in this
    organization" with "I am not going to tell you".

- **The MCP reads an agent needs to orient itself.** `me`, `project.list`,
  `organization.list`, `organization.list_members`,
  `installation.list_users` and `installation.list_service_principals`. An
  agent holding a token could act on a project only if something had told it
  the project's path out of band — every tool took a `namespace/slug` and
  nothing produced one, which is exactly the situation a shared context
  layer exists to prevent. `me` answers who the token acts as and whether
  the `installation.*` tools will answer at all, so a client can offer an
  operation instead of discovering a refusal.
  - **The tool inventory is asserted**
    (`adapters/mcp/inventory_test.go`). "Is this surface complete" was
    otherwise a question about nine files: a domain could gain an operation
    over HTTP and never get a tool, and nothing noticed. A second test
    requires every tool to describe itself, since a model picks a tool by
    its description — it immediately caught `gate.unbind` with a description
    too short to choose by. The list also records that `secret.resolve` is
    absent on purpose: it returns plaintext, and that stays reachable only
    from `adapters/cli`.

- **Documentation that says what is actually true.**
  - `docs/CURRENT-ARCHITECTURE.md` — the precedence rules between the
    architecture documents, the ADRs and the code; the decisions that are
    settled and should not be re-opened; and a register of places where the
    documents and the repository differ on purpose. The rule it exists to
    state: absence from an architecture document is not a reason to delete
    implemented behaviour.
  - `docs/AGENT-GUIDE.md` — how to operate Context Commander, written for
    an agent. Deliberately not a tool reference: the MCP registry already
    describes each method, and duplicating it produces two descriptions that
    disagree.
  - `docs/mockups/` — the component kit and the screens the design was
    agreed on, generated from one shell and one kit rather than written page
    by page, over the real brand tokens and with no hex value of their own.
  - `.claude/skills/ui-design/SKILL.md` — how the interface is built and
    what to watch for, referenced from CONTRIBUTING.md.

- **The cheap gaps from the backlog, cleared in one pass.**
  - **Membership changes are audited.** Neither `members.Service.Add` nor
    `organizations.Service.AddMember` wrote an audit row, though granting a
    role is exactly the privilege change `internal/audit` exists to record
    and "trace the origin of a change without SQL" is a stated v0.1 metric.
    The project half was the one-liner the backlog promised. The
    organization half was not: `audit_log` was project-scoped and its RLS
    policy has no separate `WITH CHECK`, so Postgres reused `USING` as the
    insert check and a row with no project could not be written at all.
    Migration 000023 gives `audit_log` an `organization_id`, a CHECK that
    exactly one scope is set, and a policy that grants access through
    either — organizations are a peer scope to projects (docs/adr/0006),
    not something nested below them.
  - **`GET /v1/projects/{ns}/{slug}/conversations`**, plus MCP
    `history.list_conversations` and `ccd history list-conversations`.
    `internal/history` could create a conversation and operate on one whose
    id you already had, and nothing could enumerate them — so the web UI's
    Conversations tab told people to paste an id, and a project's existing
    conversations were undiscoverable.
  - **`GET /v1/organizations/{id}/audit`** — the organization's own trail,
    now that there is something in it. Gated on a new `CapOrgAuditRead`
    which `RoleMember` does **not** hold: seeing who is in an organization
    and seeing who put them there are different questions, and the second is
    the more sensitive one. That is the same line `auth.CapAuditRead`
    already draws for projects, where it is withheld from
    CONTRIBUTOR/READER. On a one-person installation the distinction costs
    nothing — the only member is an OWNER.
  - **`GET /v1/organizations/{id}/members`** —
    `organizations.Store.ListMembers`/`Service.ListMembers`, the counterpart
    projects had and organizations did not. Gated on `CapOrgRead`, which
    every organization role holds, mirroring how a project member may see
    the project's member list.
  - **RLS coverage for every table that has a policy.** `domain_events`,
    `audit_log`, `skill_bindings`, `gate_bindings` and `project_keys` all
    gained a test that counts the table through `cc_app` with a principal
    who should see nothing and no filter of its own — the only shape that can
    observe a policy. Each was verified to fail with `cc_app` granted
    `BYPASSRLS`, which is the standing way to check: before this work that
    switch left all but nine tests in the whole suite passing.
    `project_keys` went to `internal/auth` rather than `internal/crypto`,
    following the latter's own note that its tests are about crypto
    correctness and access is covered there.
  - **[`docs/README.md`](docs/README.md)** — an index of what each document
    is for, and a table of every ADR and what it decided.
- **`ccd sync-skills`** — the client-side half docs/adr/0012 reserved and
  `cmd/ccd/main.go` had a comment promising: it resolves a project's
  effective skills and writes each one as `<dir>/<skill>/SKILL.md` (default
  `.claude/skills`). An MCP client gets skill content through the tools; a
  plain CLI user had no way to land it on disk at all.
  - **Incremental by construction.** A `SkillVersion` is immutable, so the
    version id a binding points at completely answers "do I already have
    this". A manifest written into the skill directory records it, and a
    sync downloads only the skills whose version actually moved — a second
    run over unchanged skills fetches nothing. `--dry-run` prints the plan;
    `--prune` (opt-in, because it deletes) removes skills this command
    wrote that the project no longer binds, and only those.
  - Skill names come from a registry other people publish into and this
    command writes to the caller's filesystem, so the directory name is a
    security boundary: anything outside a conservative allowlist collapses
    to `-`, a name that sanitizes to empty/`.`/`..` becomes the skill id,
    and a sanitized name carries an id suffix so two skills cannot collide
    on one directory. The prune path independently refuses any manifest
    entry that is not a plain child of the target directory. Unit-tested
    against `../../.ssh/authorized_keys` and friends.
- **The skill registry is browsable, and a package now lives at a scope**
  (`docs/adr/0018`, migration 000021). ADR 0012 gave the *binding* a scope
  and the package none, which left two holes at once: nothing said who may
  see a published skill, and there was no way to *find* one — a package was
  reachable only through a UUID that came from somewhere else, so an agent
  could not look for a skill it did not already know about.
  - `Skill` carries `scope`/`scope_ref` with the same shape and constraints
    as `skill_bindings`, and `skill.promote` widens it: project →
    organization → installation. Project scope is the default for a publish
    that does not say otherwise, so publishing is never accidentally a
    public act. The
    installation scope is the marketplace shelf, and putting something on it
    is an authorized act (installation admin) rather than a side effect of
    publishing. Promotion only ever widens — narrowing would break bindings
    made while the skill was visible. Authorized by the same
    `checkScopeTarget` that decides whether a caller may bind *into* a
    scope, because it is the same question.
  - **Publishing names its target scope and needs no project.** A team
    self-hosting this can put an instance-wide rule on the shelf directly
    rather than inventing a project to hang it on — an installation admin
    who belongs to no project is exactly the caller that case has
    (docs/adr/0017). Authorization is always the destination, never the
    caller's standing somewhere else. Reading the registry names no project
    either: an earlier draft demanded `CapSkillRead` on an "anchor" project,
    which every project role holds, so it only proved the caller belonged to
    *some* project — not a fact the registry cares about, and one that
    excluded the very admin a self-hosted instance wants curating its shelf.
  - The REST surface now splits where the concepts do: the registry is
    top-level (`/v1/skills` — publish, search, promote, versions, content)
    and *bindings* stay project-scoped
    (`/v1/projects/{ns}/{slug}/skills/install|override|pin|effective`). A
    package that can live above any project has no business behind a project
    path.
  - **Discovery:** `skill.search` browses and searches by name
    (case-insensitive, LIKE metacharacters escaped), `skill.versions`
    enumerates a skill's versions. Both return exactly what the caller can
    see, across every scope, and neither names a project. Also
    `GET /v1/skills?q=`, `GET /v1/skills/{id}/versions`,
    `POST /v1/skills/promote`, and `ccd skill search|versions|promote`.
  - **Change detection is the checksum**, already carried by every
    `SkillVersion` and computed over the plaintext package. A catalog entry
    reports its newest version's checksum, so a client remembers what it
    loaded and compares, instead of trusting a version number or a timestamp
    to decide whether to re-download. The `skill.search` tool description
    tells an agent to do exactly that.
  - Visibility is enforced by RLS on `skills`, with `skill_versions`
    inheriting through its parent — the identical policy `skill_bindings`
    has had since migration 000007. A deliberate exception to "authorize in
    the domain service" (CONTRIBUTING rule 7), because restating the
    predicate in Go would need to resolve organization membership, which is
    keyed by user and not by the principal a read path carries. Verified
    load-bearing: granting `cc_app` `BYPASSRLS` fails both the
    cross-project read test and the search-visibility test.
  - This replaces the narrowing shipped as a stopgap alongside migration
    000020 ("a binding you can see, or the project you published from"),
    which deferred the product question. The provenance that migration
    recorded stays, as trust metadata.
- **Refusals are now recorded, and callers are rate-limited.** Nothing in
  the server recorded a denial before this: `audit.ResultDeny` was a
  defined constant with **zero call sites**, and the server emitted no logs
  at all, so a failed authentication or a denied capability left no trace
  anywhere. Driven by two independent needs that want the same data —
  reconstructing an incident afterwards, and CRA Annex I (2)(l)'s
  requirement to record security-relevant internal activity with a user
  opt-out.
  - **`security_events` (migration 000019)** — append-only (no UPDATE/DELETE
    grant), recording `authentication_failed`, `authorization_denied` and
    `rate_limited`. Deliberately **not** `audit_log`: that table's RLS
    policy has no separate `WITH CHECK`, so Postgres reuses `USING` as the
    insert check — meaning a row saying "this principal has no access to
    project X" cannot be inserted by that principal, which is exactly the
    row worth keeping. An authentication failure has no principal or
    project at all and no home in a per-project table. Also deliberately
    **without foreign keys** on the recorded ids: a credential id that
    names nothing is the most interesting row here, and an FK would reject
    it.
  - `internal/security.Recorder` writes best-effort in its own transaction
    (a denial produced inside a transaction about to roll back must not
    take its own record with it) and never changes the caller's outcome.
    `internal/security.Service` reads, gated on installation-admin rights
    (docs/adr/0017) — a refusal timeline spans projects the caller cannot
    see, and one credential probing five projects is a pattern no
    per-project view can show. Served at `GET
    /v1/installation/security-events`.
  - Denials are recorded from `auth.AuthzService.Can`, the single place that
    decides ALLOW/DENY for project content (docs/adr/0006) — one hook
    instead of nine `checkCapability` implementations to forget it in. Wired
    through a new optional `auth.DenyRecorder` hook rather than a
    constructor parameter, because `internal/audit` and `internal/security`
    both import `internal/auth`, so the dependency had to be inverted; a nil
    recorder keeps every existing caller and test unchanged.
  - **Structured logging** (`log/slog`, JSON by default, `--log-format=text`
    for a human). The server previously logged nothing whatsoever — the
    `/data` permission bug earlier in this changelog surfaced as a bare 500
    with no diagnostic anywhere.
  - **CRA opt-out:** `--security-log=false` disables recording entirely,
    with a startup warning stating what it costs. All-or-nothing on purpose:
    a half-recorded security timeline reads as complete.
  - **`internal/ratelimit`** — a token bucket per credential (default 100
    rps, burst 200) plus a ceiling on authentications in flight (default
    64). Per credential, **not per IP**: `serve` refuses to trust
    `X-Forwarded-For` and the supported deployment is a loopback bind behind
    a reverse proxy, so a per-IP bucket would put every caller in one shared
    bucket where any one of them could lock out the rest. Per-IP limiting
    needs a trusted-proxy configuration that does not exist yet, and is
    logged in NEXT.md rather than faked. The concurrency ceiling is the part
    that bounds unauthenticated work: `cc_<any valid uuid>_<anything>`
    reaches the credential lookup — a database round trip — before being
    rejected. Both transports share one limiter, so an agent cannot double
    its allowance by switching between REST and MCP. Refusals are 429 with
    `Retry-After` (per credential) and 503 (gate saturated).
- **Phase 1 — the first usable cross-client handoff.** Two agents on two
  different clients can now complete a full handoff without copy-paste and
  without a shared credential. Everything below is one story; the pieces
  were individually buildable before and individually useless.
  - **`context.bootstrap` — one call to a usable starting state.** New
    `internal/contextpack` assembles an aggregated read model over the
    existing domains: project identity, the caller's role *and the
    capabilities it implies*, the handoff to continue from (decrypted), the
    **content** of the project's effective skills, selected artifacts, and
    the tail of the event stream with a cursor to follow along from. It
    owns no storage and no new source of truth — every field is fetched
    through the same domain service (and therefore the same capability
    check, docs/adr/0014) an adapter would call one at a time. Content is
    bounded by an explicit byte budget (256 KiB default, 8 MiB max) and
    whatever did not fit is reported in `budget.truncated` naming the tool
    that fetches it: an agent that cannot distinguish "there is nothing
    else" from "there was more and you didn't get it" acts confidently on a
    partial picture. Items are omitted whole, never cut — half an artifact
    reads exactly like a complete one. A section the caller isn't
    authorized for degrades to a truncation note rather than failing the
    pack. Artifact selection is the handoff's own referenced artifacts plus
    the `context/` logical-path prefix (the "convention" half of the
    manifest that arrives in Phase 2), or an explicit list from the caller.
    Exposed as MCP `context.bootstrap` (which the server's MCP instructions
    now name as the first call to make), `GET
    /v1/projects/{ns}/{slug}/context`, and `ccd context`.
  - **Handoff lifecycle: open → claimed → closed.** `internal/handoffs`
    hardcoded `'open'` on create and had no transition anywhere, which is
    why the web UI's Handoffs tab could only show and create. Migration
    000018 widens the status vocabulary and adds claim/close attribution
    (principal *and* client — the whole point of the domain is that agent A
    and agent B are different clients). New `Service.Claim`/`Close`/
    `Current`: the status precondition lives in the UPDATE's `WHERE`
    clause, so two clients racing to continue the same work serialize on
    the row lock and exactly one wins, the loser getting `ErrAlreadyClaimed`
    (HTTP 409 `already_claimed`) — the race is the normal case in a
    cross-client handoff, not the exotic one. `Current` answers "which
    handoff am I supposed to read?", which a list of UUIDs cannot. Both
    transitions write an audit row and an outbox event in the same
    transaction as the mutation. New: MCP `handoff.current`/`claim`/
    `close`, `GET .../handoffs/current`, `POST .../handoffs/{id}/claim`
    and `/close`, `ccd handoff current|claim|close`.
  - **`skill.get` — read a skill's content.** `internal/skills` exposed
    publish/install/override/pin/list-effective and nothing that returned
    the bytes, so an agent could install a skill it was then unable to
    load. `Service.GetVersion` returns the version's metadata, the Skill
    identity it belongs to, and the packaged content, verifying on every
    read that the bytes still hash to the checksum recorded at publish
    time: a SkillVersion row is immutable and its object write-once, but
    the object store is the half Postgres cannot protect, and handing an
    agent instructions that don't match what was reviewed and pinned is the
    exact supply-chain failure docs/adr/0012 exists to prevent (HTTP 409
    `checksum_mismatch`, distinct from "not found"). Content is now capped
    at 10 MB on both publish and read — the CLI publishes straight from a
    file with no HTTP body limit in the way, so the cap belongs at the
    domain chokepoint. New: MCP `skill.get`, `GET
    .../skills/versions/{id}`, `ccd skill get` (metadata to stderr, content
    to stdout, so `> skill.md` writes the package and nothing else).
  - **A supported Docker Compose quickstart** (`deploy/quickstart/`,
    [`docs/quickstart.md`](docs/quickstart.md)): Postgres, migrations as
    their own service (they run as `cc_owner`, which the server must never
    hold — docs/adr/0002), and the server, so a plain `docker compose up -d`
    yields a migrated database and a running server. Deliberately separate
    from `deploy/docker-compose.yml`, which is the *development*
    environment and stays unchanged. Covers bootstrap, the handoff loop,
    per-agent credentials, and a backup/restore procedure for both stateful
    halves.
  - **Two named MCP clients, not "works with any MCP":** Claude Code and
    Codex CLI, with their configurations committed in
    `deploy/mcp-clients/` and an executable smoke test
    (`adapters/mcp/clients_test.go`) that *parses the committed fixtures*,
    derives the endpoint and Authorization header each client would send,
    and runs the real handshake plus a `context.bootstrap` call with them.
    A test with its own copy of the config would keep passing while the
    file a user actually copies rots.
  - **E2E reference scenario** (`adapters/http/e2e_handoff_test.go`):
    client A writes artifacts, publishes and installs a skill and creates a
    handoff; client B — a different principal with its own credential,
    having seen none of A's conversation — bootstraps, receives the actual
    *content* of A's artifacts and skills, claims the handoff, finishes and
    closes it; a second claim is refused; A's token is revoked and stops
    working immediately while B's keeps working.
- **`auth.CapabilitiesFor`** enumerates a role's capabilities (sorted,
  stable). A description of an existing grant, never a decision — nothing
  authorizes anything by consulting it instead of `Can`/`RoleCan`.
- **Administration page (web UI):** `GET /v1/me` gained
  `is_installation_admin` (a second, separate transaction from the rest of
  `getMe` — nesting it in the first would risk pool exhaustion, same
  reasoning as `internal/skills`/`internal/gates`' `checkScopeTarget` —
  backed by a new, ungated `installation.Service.IsAdmin`: this is the
  caller's own status, not access to someone else's data, same reasoning
  `organizations.Service.ListMine` already uses). It's the web UI's only
  signal for whether to show the "Administration" nav entry/route at all.
  `web/src/pages/Administration.tsx`: a read-only installation-admins
  list (no grant/revoke button — that stays CLI-only, docs/adr/0017), a
  create-user form, a register-service-principal form, and a "load a
  principal's tokens" section (issue/list/revoke, `ConfirmDialog` on
  revoke, same shape as `AccountTokens.tsx`'s self-service page).
- **Installation-admin authorization tier (docs/adr/0017):** a new
  `internal/installation` package closes the last unbuilt piece of the
  identity model — `installation_admins` (migration 000017), keyed by
  `user_id` (a ServicePrincipal can never hold installation-admin rights),
  with its own `Capability`/`RoleCan`, mirroring `internal/organizations`'
  authorization shape (docs/adr/0006). `ccd bootstrap`'s first user is now
  automatically granted installation-admin rights — otherwise nobody could
  ever become one without direct database access. Every later grant is
  `ccd installation grant-admin --email <email>`, a `--database-url`-only
  operator command with no HTTP/MCP equivalent: no installation admin can
  mint another over the network, a deliberate scope decision confirmed
  with the maintainer before implementation, not an oversight.
  - New HTTP endpoints (all installation-admin-gated): `POST
    /v1/installation/users` (admin-driven user creation),
    `POST /v1/installation/service-principals` (agent registration —
    `identity.CreateServicePrincipal`/`CreatePrincipalForService` had zero
    callers before this), `POST`/`GET`/`DELETE
    /v1/installation/principals/{id}/tokens` and `/v1/installation/tokens/{id}`
    (cross-principal credential management, deliberately separate from
    `/v1/me/tokens`'s self-only endpoints — `internal/identity` gained
    `RevokeCredentialByID`, with no ownership check, for this), and
    `GET /v1/installation/admins`. Matching `ccd installation ...` CLI
    subcommands and `installation.*` MCP tools.
  - `internal/skills` and `internal/gates` installation-scope bindings now
    go through a real capability check (`installation.Store.IsAdmin`)
    instead of the old hard-coded `ErrUnsupportedScope` rejection
    ("operator-seeded only") — `skills.NewService`/`gates.NewAdminService`
    both gained a required `*installation.Store` parameter. A non-admin
    gets the ordinary `ErrForbidden` every other denied scope check
    already returns; a real installation admin can now actually create an
    installation-scope skill/gate binding through the API, not just via
    direct-database seeding.
  - Backend only — no web UI yet (`NEXT.md`'s Phase 3 UI is still open).
- **Web UI phase 2 — Handoffs/Conversations/Events project tabs:** wired
  three domains that already had working HTTP/MCP/CLI adapters but no UI
  (`internal/handoffs`, `internal/history`, `internal/events`) into three
  new `ProjectDetail` tabs, built on phase 1's component library.
  - **Handoffs:** list (with a status filter) + detail view, and a create
    form for CONTRIBUTOR+ (`CapHandoffWrite`). The backend never
    transitions a handoff out of `"open"` — there's no claim/close
    endpoint anywhere — so the UI only ever shows/creates, matching what
    the API actually supports.
  - **Conversations:** create-or-load-by-id (there is no "list
    conversations" endpoint, same "no browse endpoint yet" shape already
    used by Skills' install form — see `NEXT.md`), then create external
    sessions, append history objects (content is encrypted server-side;
    the response's base64 content is decoded client-side for preview),
    and view the lineage graph as a flat edge list.
  - **Events:** read-only outbox feed using `after_seq`/ascending
    pagination — the opposite cursor direction from Audit's
    `before_id`/descending keyset pagination, so it's a separate "Load
    more" implementation, not a reused hook.
  - `web/src/lib/api.ts` gained the `Handoff`/`HandoffDetail`/
    `Conversation`/`ExternalSession`/`HistoryObject`/`LineageEdge`/
    `ProjectEvent` types and matching client methods; `web/src/lib/roles.ts`
    gained `canWriteHandoffs`/`canWriteHistory` (CONTRIBUTOR+, mirroring
    `internal/auth`'s `CapHandoffWrite`/`CapHistoryWrite` grants).
- **Web UI design system (phase 1 of `docs/context-commander-ui-spec.md`):**
  brand tokens (`docs/brand/tokens/*`) wired into Tailwind as `cc-*` utility
  classes, live System/Light/Dark theme switching (`web/src/theme/`,
  persisted to `localStorage`), the real brand logo/favicon (`web/public/brand/`)
  replacing the plain-text header, and a shared component library
  (`web/src/components/`: `PageHeader`, `ProjectContextHeader`, `DataTable`,
  `StatusBadge`, `ScopeBadge`, `PrincipalBadge`, `EmptyState`,
  `ConfirmDialog`) retrofitted onto all 11 existing pages plus `Shell.tsx`.
  Destructive actions (delete secret, revoke token, unbind gate) now go
  through a confirm dialog instead of firing immediately. No backend
  changes, no new pages/routes — see
  `docs/plans/2026-09-02-design-system-phase-1.md`.
- **Dockerized dev deployment:** a root `Dockerfile` (distroless, static,
  embeds the committed `web/dist` — no Node stage) plus an opt-in `app`
  service in `deploy/docker-compose.yml`, gated behind `profiles: ["app"]`
  so `make dev-up`/`make test` keep only starting Postgres/MinIO. Serves on
  `:8490` (not `8470`, to leave room next to docker-commander on the same
  host) with `--insecure-allow-cleartext` since `0.0.0.0` inside the
  container isn't loopback — Docker's own network isolation (the port is
  published to `127.0.0.1` only) is the actual boundary, same as
  postgres/minio already have. See README "Running entirely in Docker".
- **Web UI v1 follow-ups:** the four items deliberately left out of v1
  (`NEXT.md`) now ship.
  - Gates/Skills tabs gained write actions (bind/unbind, publish/install/
    override/pin/unpin) — the HTTP endpoints already existed; this was a
    frontend-only change (`web/src/pages/project/Gates.tsx`, `Skills.tsx`).
    Also fixed a latent bug found while touching it: the Skills tab read a
    `skill_name` field the backend's `skillBindingResponse` never had, so
    every installed skill's name silently rendered blank.
  - `internal/projects.Store.ListMembers` plus `GET /v1/projects/{ns}/{slug}/members`
    and an MCP `project.list_members` tool — the Members tab was previously
    add-only, with no way to see who's already a member. Gated by
    `auth.CapMemberRead` (granted to every role, unlike `CapMemberManage`),
    so the Members tab now shows the list to a READER too, not just
    ADMIN/OWNER.
  - Self-service PAT issuance, listing, and revocation — `POST/GET
    /v1/me/tokens`, `DELETE /v1/me/tokens/{id}`, a new `/tokens` page in the
    web UI. Deliberately self-only: `internal/identity` has no authz layer
    and `client_credentials` has no RLS, so every handler uses
    `principalIDFrom(ctx)` as the sole target and never a principal id from
    the request body — `RevokeCredential`'s `WHERE id=$1 AND
    principal_id=$2` is what actually enforces this, not a separate
    ownership check. `internal/identity.ValidateExpiresAt` rejects a
    past `expires_at`.
  - Real keyset pagination for the audit log: `internal/audit.QueryOptions.BeforeID`
    (`AND id < $N`, matching `ORDER BY ts DESC, id DESC`), exposed as
    `?before_id=` and driving a "Load more" button on the Audit tab —
    replacing the old hard 500-row cap with no way to see further back.

- **Web management UI (v1):** a React/Vite frontend (`web/`), embedded into
  the `ccd` binary via `go:embed` and served as the SPA fallback of `ccd
  serve` (skip with `--dev` to run `cd web && npm run dev` separately
  instead). Authenticates with a pasted PAT, same as the CLI — there's no
  password/session backend (ADR 0009 keeps PAT issuance CLI-only). Covers a
  project/organization dashboard and, per project, Members (add, role-gated),
  Artifacts (browse/read/version history), Secrets (list/create/delete),
  Skills and Gates (read-only), and an Audit log (ADMIN/OWNER-only, matching
  `CapAuditRead`) with filters.
- Three small HTTP endpoints and domain methods the UI needed and nothing
  had before: `GET /v1/me` (resolve the caller's own identity —
  `identity.Store.GetUser`/`GetServicePrincipal`), `GET /v1/me/projects` and
  `GET /v1/me/organizations` (`projects.Store.ListForPrincipal`,
  `organizations.Store.ListForUser`/`Service.ListMine`), backed by new
  indexes on `project_members(principal_id)` and
  `organization_members(user_id)` (`migrations/000016`). The audit log HTTP
  response also now carries `principal_id`/`actor_email` (batch-resolved via
  `identity.Store.GetUsersForPrincipals`) — it used to drop `Record`'s
  `PrincipalID` entirely, so there was no way to see who did what.
- Domain packages: Handoffs (§9), History/session lineage (§10), Skill
  Registry (§12, ADR 0012), Gates (§13), Secrets (§5.4) — each with a domain
  service, migrations, and HTTP/MCP/CLI adapters.
- Events (§11) delivery: `Service.List` as a poll-only surface over the
  transactional outbox — deliberately no push/wake-up (§11.2) — plus its
  HTTP/MCP/CLI adapters.
- Organizations hardening: `organizations.Capability`/`RoleCan` as a type
  distinct from `internal/auth.Capability` so org-admin authorization can
  never merge with project-content authorization (ADR 0006), plus the
  `TestOrganizationOwnerHasNoImplicitProjectAccess` negative test ADR 0006
  requires.
- Audit expansion (`internal/audit`) with a real service and integration
  tests.
- `docs/testing.md` — the two real test tiers, why integration tests run
  against the RLS-subject `cc_app` role, and where adversarial/negative
  tests live.

### Changed

- **The integration suite runs in ~20 seconds instead of minutes.**
  `internal/dbtest.New` started a whole Postgres container per test —
  ~2.4 s of image boot plus a full 18-migration run, 209 times across the
  repo, which was roughly eight minutes of the suite spent watching
  Postgres start while the tests themselves took ~0.5 s each. It now starts
  one container per test binary, migrates a template database once, and
  clones it per test (`CREATE DATABASE ... TEMPLATE`, dropped on cleanup),
  which costs ~150 ms. The isolation these tests need is isolation of
  *data*, and that never required a container each. `New`'s signature and
  contract are unchanged, so no test was touched.
  - Verified rather than assumed, since a clone that quietly lost a
    database-level property would make every RLS test in the repo pass for
    the wrong reason: `internal/dbtest` now has its own tests pinning that
    each test gets a separate database, that `cc_owner` still owns the
    tables, that `cc_app` is neither owner nor `BYPASSRLS`, that RLS is
    enabled, and that the clone is fully migrated. End-to-end, breaking
    `project_members`' RLS policy still fails
    `internal/db`'s `TestSetLocalDoesNotLeakAcrossPooledConnections`,
    confirming policies are genuinely enforced on a cloned database.
  - Noted while doing this, not fixed: `internal/handoffs`'
    `TestRLSIsolationBetweenProjects` passes with that table's RLS policy
    replaced by `USING (true)`. It asserts through `Service`, whose
    capability check and `WHERE project_id = $1` already produce the
    expected result, so it does not actually exercise RLS despite its name.
    Pre-existing, unrelated to this change.

- **Unified keyset pagination across every growing list** — the last Phase 0
  release blocker. `artifacts`, `handoffs` and `secrets` had no pagination at
  all (a project with more rows than a screen had no way to reach the rest);
  `history.ListHistoryObjects` was hard-capped at 1000 rows with nothing past
  it reachable; `events` and `audit` each had their own cursor shape. All six
  now share one contract — `limit` + an opaque `cursor` in, rows +
  `next_cursor` out — over HTTP, MCP and the CLI. See cookbook §22.1.
  - **Breaking response shape:** list endpoints return
    `{"items": [...], "next_cursor": "..."}` instead of a bare JSON array. An
    array has nowhere to put "there is more, continue from here", which is the
    whole problem. `next_cursor` is omitted on the last page, so "is there
    more" is a field's presence rather than a guess from the row count.
  - **Breaking query params:** audit's `?before_id=` and events' `?after_seq=`
    are replaced by `?cursor=`. `ccd event list --after-seq` survives as a
    shorthand, because every output line starts with the event's seq and
    resuming from one you just read shouldn't require saving a cursor.
  - New `internal/paging` holds the shared primitives. Cursors are opaque and
    carry their own kind, so one echoed to a differently-ordered endpoint is
    rejected (HTTP 400) rather than reinterpreted as a position it never
    meant.
  - Timestamp-ordered lists key on `(timestamp, id)` as a row-value
    comparison, not on the timestamp alone: two rows can share a `created_at`
    to the microsecond, and a timestamp-only cursor then skips every row but
    one of the colliding group. The regression tests force that collision
    explicitly — writing rows in a tight loop does *not* produce it, and the
    first version of those tests passed against a deliberately broken cursor
    because of that.
  - Services ask the database for `limit + 1` rows, so a cursor is returned
    only when another row actually exists. The web UI's "Load more" follows
    that, replacing a `page.length >= PAGE_SIZE` guess that both hid rows
    behind a missing button and offered a button that returned nothing.
  - Web UI: `useCursorList` + `LoadMore` give Artifacts, Handoffs,
    Conversations and Secrets the "Load more" that only Audit and Events had.
  - Deliberately not paginated, with reasons in cookbook §22.1:
    `skill.list_effective` (composition happens after the read, so paging
    would change which binding wins) and the member lists (bounded sets).

### Fixed

- **Every server without LDAP answered the sign-in screen, and every mistyped
  password, with a 500.** Present since LDAP sign-in landed (2026-10-06).
  `ldapFromFlags` returned a nil `*directory.LDAP`, which stored in the
  `Deps.Directory` interface is not a nil interface — so `d.Directory != nil`
  held, `GET /v1/auth/methods` panicked naming the provider, and a failed
  local password fell through to a "directory" that was a nil pointer. The
  UI's fallback (show both forms when the methods probe fails) hid the first
  half; the second read as "the server is broken" to anyone who typed a
  password wrong. The adapter's tests build `Deps` by hand and could not see
  it; found by running `ccd serve` itself for the OIDC work.
  - `ldapFromFlags` now returns the interface with an explicit nil, and
    `adapters/cli/serve_directory_test.go` assigns its result to the
    interface exactly as `Deps` does — checked to fail against the old
    signature, since comparing the pointer directly passes against the bug.

- **Creating a user with an address someone already had answered 500.**
  `users.email` is UNIQUE, and the constraint violation travelled to the
  adapter as an unclassified error, so an operator who simply created the
  same person twice was told their installation had failed. It is now
  `identity.ErrAlreadyExists` and a 409 saying which field clashed —
  "internal error" tells an operator something is broken, while "a user with
  this email address already exists" tells them what to do next.
  `internal/identity/duplicate_integration_test.go` holds the behaviour, and
  records the asymmetry it exposed: `service_principals.name` carries no
  UNIQUE constraint, so two agents may share a name today. Adding one needs
  a migration and a decision about existing rows, so it is written down
  rather than changed quietly.

- **A project could never adopt a newer version of a skill.**
  `skill_bindings` had no uniqueness on `(scope, scope_ref, skill_id)`, so
  installing a skill a scope already bound added a *second* row; and
  `ListEffective` composes by scope rank only, so two bindings of equal rank
  left the winner undefined — in practice the older one kept winning.
  Since docs/adr/0012 forbids `skill.publish` from touching a pinned binding
  and no upgrade operation exists, installing again was the only move
  available, and it silently did nothing. Migration 000022 deduplicates
  (keeping the most recently installed row per group) and adds
  `UNIQUE NULLS NOT DISTINCT (scope, scope_ref, skill_id)` — `NULLS NOT
  DISTINCT` because `scope_ref` is NULL for installation scope, which the
  default SQL rule would have exempted from the constraint entirely.
  `Install` and `Override` now upsert, so installing again *moves* the
  binding, which is what the word means to anyone typing it.
  - Found by running `ccd sync-skills` against a live server rather than
    only in tests: it reported "unchanged" for a skill whose new version had
    just been installed, which was correct — the binding really had not
    moved.
- **Skill content could be read across project boundaries.** `skill.get`
  (added in Phase 1) authorized reads against an *anchor* project the caller
  picks, and `skills`/`skill_versions` carry no RLS — so any principal
  holding `CapSkillRead` anywhere, which every project role does, could read
  the content of any version whose UUID it knew, including one published
  inside a project it was not a member of. Confirmed by probe before fixing:
  a READER in an unrelated project read back a runbook published in someone
  else's project.
  - Migration 000020 records `published_in_project` and `published_by` on
    `skill_versions` — provenance `Publish` already had (it takes a
    projectID and checks `CapSkillPublish` on it) and was discarding. The
    rule is now: **you may read a skill's content if you can see a binding
    for it, or if you are a member of the project it was published from.**
    An unreadable version returns not-found rather than forbidden, the same
    reasoning `projects.Resolve` uses for a non-member.
  - Everything that worked still works: an installation-scope binding is
    visible to every principal, so installation-wide skills stay
    installation-wide; effective skills resolve through bindings the project
    can see; and a publisher reads its own package back before anyone has
    installed it. Each of those is pinned by a test, alongside the
    cross-project denial.
  - Deliberately *not* a decision about what the registry is — ADR 0012
    scopes the binding, not the package, and whether packages are
    instance-wide, organization-scoped or explicitly promoted is still open
    (NEXT.md). This records the provenance every one of those answers needs.
- **Four "RLS isolation" tests did not test RLS.** `internal/handoffs`,
  `internal/history` and `internal/secrets` each had a
  `TestRLSIsolationBetweenProjects` that passed unchanged with the table's
  policy replaced by `USING (true)`: they assert through the Service, whose
  capability check and explicit `WHERE project_id = $1` produce the expected
  result on their own. `internal/artifacts` — the domain that actually holds
  project content — had no RLS test at all, while its fixture comment
  claimed its tests "genuinely exercise RLS". All four now count a table
  through `cc_app` with the caller's identity set and no project filter,
  which is the only shape that can observe the policy; each was verified to
  fail with RLS disabled.
  - Found by granting `cc_app` `BYPASSRLS` and running the suite: **only
    nine tests in the entire repo fail** with Row-Level Security effectively
    off. `domain_events`, `audit_log`, `skill_bindings`, `gate_bindings` and
    `project_keys` remain uncovered — logged in NEXT.md rather than fixed
    here.
- **Three defects in the Phase 1 context pack, found in code review before
  merge.** All three shared a shape: the pack told the caller something that
  was not true, in a way the caller could not detect.
  - **Convention-selected artifacts vanished behind unrelated activity.**
    `internal/contextpack` listed artifacts with the general listing —
    ordered by `updated_at` across *every* artifact in the project, default
    limit 100 — and filtered the `context/` prefix afterwards, so a
    must-read file nobody had touched lately fell off the end of that page.
    One old `context/instructions.md` plus a hundred newer unrelated writes
    produced a pack with no instructions in it and an empty
    `budget.truncated` claiming it was complete. The prefix is now filtered
    in SQL by a new `artifacts.Service.ListByPathPrefix` (keyset-paginated
    by logical path, `LIKE` prefix properly escaped so a path containing
    `%` or `_` can't act as a wildcard), and the cap now counts only
    artifacts under the prefix — which is what makes "a project with more
    must-read files than this has outgrown the convention" a true statement
    rather than the misleading comment it was. Hitting it is reported.
  - **The continuation cursor could outrun the pack's own content.** The
    event boundary was captured *last*, after every content section had
    been read in its own transaction, so a write landing mid-assembly was
    missing from the content *and* behind a cursor that would never report
    it — invisible from both directions, the one outcome an agent cannot
    recover from. The boundary is now taken before any content is read: the
    cursor may replay an event the pack already reflects, which costs a
    wasted call, instead of losing one, which costs a wrong answer. Pinned
    by an internal test that lands a write in exactly that window (verified
    to fail against the previous ordering).
  - **Nothing said *who* held a claimed handoff.** The lifecycle recorded
    `claimed_by_principal` and `claimed_by_client`, but MCP returned
    neither, the context pack returned neither, and HTTP omitted the client
    id. A claim whose response was lost therefore left the claimer unable
    to recognize its own work on the retry — `handoff.current` showed
    "claimed" either way, and a principal id would not have settled it
    since two clients can share one. Both ids now travel through HTTP, MCP
    and the pack, and MCP additionally answers the question directly with
    `claimed_by_you`, computed against the client credential the session
    authenticated with. The `handoff.current`/`handoff.claim` tool
    descriptions asserted the opposite ("claimed means another client
    already did") and were corrected — a wrong description steers the model
    as surely as wrong data.
- **The Docker image could not write artifacts at all.** `/data` (the
  filesystem ObjectStore root, `$CC_STORAGE_DIR`) did not exist in the
  image, so Docker created the volume mount point as `root:root` while the
  container runs as `nonroot` (uid 65532) — every artifact and skill write
  failed with permission denied, surfacing as a bare HTTP 500, in a
  distroless image with no shell to `chown` it afterwards. The image now
  ships an empty `/data` owned by 65532:65532 for Docker to seed the volume
  from. Found by actually running the new quickstart rather than reviewing
  it.

- **Concurrent writes to the same secret silently lost one.**
  `internal/secrets.LocalEncryptedBackend.Store` read the current version and
  then upserted version+1 with nothing serializing the two steps, so N
  concurrent rotations all read version *N* and all wrote *N+1*. Confirmed
  before fixing: 8 concurrent rotations left the stored version at 4 instead
  of 9. Nothing surfaced it, because the AEAD associated data stays
  self-consistent (both writers bind *N+1*) and the surviving value decrypts
  normally. Now serialized per `(project_id, name)` with a transaction-scoped
  advisory lock. `SELECT ... FOR UPDATE` would not have covered it: on a
  secret's first write there is no row to lock yet, and that is the worse
  case — two writers that both see no row each mint their own `id` and bind it
  into the AAD, while the upsert's `DO UPDATE` leaves the first inserter's
  `id` on the row, so a ciphertext can end up bound to an `id` the row no
  longer carries and stop decrypting at all.
- **The first two concurrent writes to a new project could both fail.**
  Found while fixing the above, and the broader of the two:
  `internal/crypto.Provider.ensureProjectKey` had the same read-then-insert
  shape, so writes arriving together at a brand-new project all saw
  `ErrNoProjectKey` and all inserted `key_version` 1. All but one failed on
  `project_keys`' unique constraint, surfacing as an opaque SQLSTATE 23505 —
  and because every encrypting domain (artifacts, handoffs, history, secrets)
  provisions the key lazily through this one path, it was not a secrets
  problem at all. Reproduced at 4 failures out of 16 concurrent writers.
  The lock is taken only on the path that would insert, and the key is
  re-read under it, so the common case — a project whose key already exists —
  still takes no lock and no extra round trip. `RotateProjectKey` takes the
  same lock, for the same read-then-insert reason.
  - New shared primitive `db.AdvisoryXactLock` with a `LockClass` registry
    (`internal/db/advisory.go`): advisory locks share one flat, cluster-wide
    key space, so every class used anywhere is declared in one const block,
    with the nesting order (secret value, then project key — never the
    reverse) documented where it can be checked.
  - Regression tests for both, each verified to fail against the unfixed
    code. `docs/gotchas.md` records why the first version of one of them
    passed anyway: a barrier placed around the transaction rather than
    inside it tests connection setup, not concurrency.

- **Security — an ADMIN could escalate to OWNER by adding a principal they
  control.** Both `POST /v1/projects/{ns}/{slug}/members` and the
  `project.add_member` MCP tool accepted any of the four roles once the
  caller passed a bare `auth.CapMemberManage` check — which `RoleAdmin`
  holds, deliberately *without* `CapProjectDelete`. An ADMIN could therefore
  add a second principal as OWNER and exercise ownership through it, which is
  ownership transfer by a longer route. `projects.Store.AddMember` is a plain
  `INSERT` with no `ON CONFLICT`, so an ADMIN could not rewrite their own
  membership row — the escalation needed a second principal, which is why
  nothing surfaced it.
  - Granting OWNER is now its own capability, `auth.CapMemberGrantOwner`,
    held by `RoleOwner` alone and checked on top of `CapMemberManage`.
  - The check lives in a new `internal/members.Service` — the domain
    chokepoint ADR 0014 requires — not in the two adapters that each carried
    their own copy, so a third adapter cannot reintroduce the hole by
    forgetting it. It is a package of its own rather than a service inside
    `internal/projects` because `internal/auth` imports `internal/projects`
    for `projects.Role`; a `projects.Service` holding an `*auth.AuthzService`
    would be an import cycle. `internal/projects` stays the store, with no
    authorization of its own.
  - The same hole existed at organization scope and is closed the same way:
    `organizations.CapOrgGrantOwner` (OWNER-only) gates promoting anyone to
    organization OWNER, on top of `CapOrgManageMembers`, which ADMIN holds.
  - Both services now reject an unrecognized role (`ErrInvalidRole`, HTTP
    400) instead of letting it reach the database, where `RoleCan` would
    later map it to no capabilities at all.
  - Web UI: the role select no longer offers OWNER to a caller who cannot
    grant it (`canGrantOwnerRole` in `web/src/lib/roles.ts`), on both the
    project Members tab and the organization detail page — a display
    decision only; the server re-checks every request.
  - Regression tests at all three levels: the pure capability matrices
    (`internal/auth`, `internal/organizations`), the domain services against
    a real Postgres, and end-to-end over HTTP — including that a denied
    grant writes no row, not merely that it returns 403.

- **CI:** `ci` workflow (`lint`, `gitleaks`) failed on every push since
  2026-08-27. `golangci-lint-action@v6` installed the last v1.x binary
  (v1.64.8, built with go1.24), which refuses to run against `go.mod`'s
  `go 1.27.0` and can't load the v2-format `.golangci.yml`; bumped to
  `@v9`, which installs golangci-lint v2. `gitleaks/gitleaks-action@v2`
  requires a paid `GITLEAKS_LICENSE` for org-owned repos; replaced it with a
  direct `gitleaks` CLI install/run step (same open-source scanner, no
  license). The real scan then flagged fixture credentials in
  `secretscanner_test.go`/`engine_integration_test.go`/
  `service_integration_test.go` as false positives — added `.gitleaks.toml`
  allowlisting those three test files. Also bumped `actions/checkout` and
  `actions/setup-go` to v7 (clears the Node 20 deprecation warnings).
- **Security:** organization-scope gate bindings were hidden by RLS from a
  principal who belonged to a project under the organization but had no
  separate `organization_members` row, so a mandatory organization-wide gate
  could silently fail to run for project-only members and service principals.
  Migration `000012` makes organization bindings readable through project
  membership while retaining the original, narrower mutation rules; regression
  tests verify both that the gate executes and that this added read visibility
  cannot be used to delete the binding (`migrations/000012_*`,
  `internal/gates/engine_integration_test.go`,
  `internal/artifacts/service_integration_test.go`).
- **Security:** `skills.Service.Install` and `gates.AdminService.Bind`/`Unbind`
  authorized a project-scope mutation using only the caller-supplied anchor
  project's capability, never checking the capability against `scopeRef` —
  the project the binding was actually written into or deleted from. A
  principal with the right capability on any one project they belong to
  could install a skill into, or unbind a gate from, any other project they
  hold even a READER membership in. `checkScopeTarget` now authorizes
  `scopeRef` directly (`internal/skills/service.go`, `internal/gates/admin.go`).
- **Security:** `artifacts.Service.Write` passed `orgID = nil` to
  `gates.Engine.Evaluate` unconditionally, so an organization-scope gate
  binding (e.g. a mandatory secret scanner) never matched and silently never
  ran on any artifact write. `Write` now resolves the project's real
  organization id before evaluating gates.
- **Security:** `POST /projects/{ns}/{slug}/members` and `project.add_member`
  called `projects.Store.AddMember` directly after only proving the caller
  could resolve the project, so any project member — including a READER —
  could add an arbitrary principal as `OWNER`. Both adapters now check
  `AuthzService.Can(CapMemberManage)` before the mutation
  (`adapters/http/projects.go`, `adapters/mcp/tools_project.go`).
- **Security:** `skills.Service.Override`'s non-overridable check queried
  `skill_bindings` under the caller's own RLS context, which hid an
  organization-scope binding from a project-only admin who was never a
  separate `organization_members` row — so the check silently saw zero rows
  and let the override through, bypassing ADR 0012's `overridable=false`
  guarantee. `Override`/`ListEffective` now derive the project's organization
  server-side (never as adapter-supplied input) and migration `000013` makes
  organization bindings readable through project membership, mirroring
  `000012`'s split for `gate_bindings` (`internal/skills/service.go`,
  `migrations/000013_*`).
- **Security:** a `gate_bindings` row naming an unregistered gate provider
  (a typo, a removed provider, an incomplete deployment) was silently skipped
  during evaluation and returned `ALLOW` — a mandatory security gate could be
  disabled by accident with no error anywhere. `AdminService.Bind` now
  rejects unknown gate names at bind time, `Engine.Evaluate` fails closed
  (errors, never `ALLOW`) on one, and `ValidateRegisteredBindings` checks
  enabled installation-scope bindings at `serve` startup
  (`internal/gates/engine.go`, `internal/gates/admin.go`,
  `internal/gates/gates.go`).
- **Security:** `ccd serve` defaulted to `:8080` with plain `ListenAndServe`,
  so bearer tokens and decrypted project content traveled in cleartext on
  any host that could reach the port. The default is now a loopback bind
  (`127.0.0.1:8080`); a non-loopback `--addr` is refused unless
  `--tls-cert`/`--tls-key` (enabling `ListenAndServeTLS`) or an explicit
  `--insecure-allow-cleartext` override is given (`adapters/cli/serve.go`).
- **Security:** `skill_bindings` had independent `skill_id`/`skill_version_id`
  foreign keys with no relationship between them, so `Install`/`Override`
  could pair one skill's identity with another skill's `SkillVersion` — and
  `ListEffective` groups/shadows by the claimed `skill_id`, handing a
  consumer content that never went through the identity/policy it evaluated.
  `skill_versions` now has a composite `(id, skill_id)` key and
  `skill_bindings` a matching composite FK (migration `000014`); the service
  also validates the pairing itself, returning `ErrSkillVersionMismatch`
  (`internal/skills/service.go`, `migrations/000014_*`).
- **Security:** `skills.Service.Publish` committed the `skill_versions` row
  before uploading its content to `ObjectStore`; a failed upload left a
  permanent, installable version pointing at content that was never written,
  with no retry or repair path. `Publish` now uploads under an immutable
  UUID-based key first and only commits the version row once that succeeds —
  a failed second-phase commit leaves an unreferenced storage object instead
  of a broken installable version (`internal/skills/service.go`).
- **Security:** `history.Service`'s session/history-object mutations accepted
  a caller-supplied `conversation_id`, `parent_external_session_id`,
  `external_session_id`, or `derived_from` with no check that the referenced
  row belonged to the same project (or conversation) — a contributor to one
  project could reference, and probe the existence of, another project's
  lineage. Composite foreign keys now require project (and, where
  conversation-scoped, conversation) to match; a violation maps to
  `ErrInvalidReference` instead of an opaque constraint error
  (`internal/history/service.go`, `migrations/000015_*`).
- Several JSON request bodies (`projects`, `secrets`, `history`,
  `organizations`, `handoffs`) were decoded with no size limit at all, and
  the ones that had one used a bare `io.LimitReader` inconsistently; the
  history endpoints buffered a full conversation's ciphertext and every
  decrypted body in one transaction with no cap, and `events.Service.List`
  passed a caller-supplied `limit` straight to SQL. All JSON bodies now go
  through a shared `http.MaxBytesReader`-backed decoder, `history` gained a
  domain content limit and a bounded `ListHistoryObjects` query, event
  listing is capped the same way `internal/audit` already was, and the HTTP
  server now sets `ReadTimeout`/`WriteTimeout`/`IdleTimeout`
  (`adapters/http/errors.go`, `internal/history/*.go`,
  `internal/events/service.go`, `adapters/cli/serve.go`).
- `secrets.Service.Create` accepted names its own `secrets.Parse` would
  later reject (e.g. a name containing `/`), producing a `Reference` string
  that couldn't round-trip and that HTTP `DELETE` couldn't address either.
  Name validation is now centralized in `secrets.ValidateName` and enforced
  by `Create`/`Delete` (`internal/secrets/reference.go`,
  `internal/secrets/service.go`).

[Unreleased]: https://github.com/koduj-dev/context-commander/compare/v0.1.0-beta.7...HEAD
[0.1.0-beta.7]: https://github.com/koduj-dev/context-commander/compare/v0.1.0-beta.6...v0.1.0-beta.7
[0.1.0-beta.6]: https://github.com/koduj-dev/context-commander/compare/v0.1.0-beta.5...v0.1.0-beta.6
[0.1.0-beta.5]: https://github.com/koduj-dev/context-commander/compare/v0.1.0-beta.4...v0.1.0-beta.5
[0.1.0-beta.4]: https://github.com/koduj-dev/context-commander/compare/v0.1.0-beta.3...v0.1.0-beta.4
[0.1.0-beta.3]: https://github.com/koduj-dev/context-commander/compare/v0.1.0-beta.2...v0.1.0-beta.3
[0.1.0-beta.2]: https://github.com/koduj-dev/context-commander/compare/v0.1.0-beta.1...v0.1.0-beta.2
[0.1.0-beta.1]: https://github.com/koduj-dev/context-commander/releases/tag/v0.1.0-beta.1
