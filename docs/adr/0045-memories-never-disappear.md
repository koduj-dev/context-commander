# 0045. Memories never disappear: versions, and a lineage of what replaced what and why

## Status

Accepted, 2026-12-01. Amends [ADR 0025](0025-memories.md), which kept no
history of a memory's text, let a memory be deleted outright, and recorded
a replacement as one `superseded_by` pointer.

## Context

Memories are how a team's agents keep what they learned: decisions,
causes, gotchas. A colleague trying the product on real work put the
problem plainly. Half of what was written down today will be wrong in a
month. An agent that acts on a stale memory does harm. And a memory
without an author and a date is hard to judge. The maintainer added the
other half: no memory should ever disappear, and like ADRs they need a
hierarchy and a trace of what replaced what when a decision changed, and
why.

Before this ADR, a memory could be lost or lose its history in three
ways:

- **Delete.** Any CONTRIBUTOR could remove one in the interface. A memory
  it had replaced was left pointing at nothing.
- **Edit.** An edit overwrote the text in place. The version number moved,
  but nothing kept what it said before.
- **Supersede.** This set a single `superseded_by` on the old memory. It
  recorded no reason, no author and no time. One decision could not
  replace several findings, and a superseded memory could be set active
  again, silently cutting the chain.

## Decision

**No one deletes a memory.**

- The interface, the HTTP API and the service lose delete.
- `cc_app` loses the `DELETE` grant on `memories`, so the database refuses
  even a code path that forgets.
- A memory that is no longer relevant is archived. One that is no longer
  true is superseded. Both stay readable.
- The only removals left are the operator's, as `cc_owner`: purging a
  deleted project ([ADR 0036](0036-project-deletion-legal-hold-and-purge.md)),
  and retention by age
  ([ADR 0039](0039-retention-by-age.md)), which stays off unless the
  operator turns it on. Retention never removes a memory that takes part in
  a lineage, because removing a link would break the chain for everything
  on either side of it.

**Every edit keeps the previous version.**

- Before `memory.update` writes, the state it replaces goes into
  `memory_versions`: text, metadata and who wrote that version.
- The row is copied as stored, ciphertext included, still sealed under its
  own version's encryption context. Nothing is re-encrypted, and the copy
  is exactly what was there.
- `cc_app` may only insert and read the table. Versions count against the
  storage quota like the memory itself.
- `memories` gains `updated_by_principal` and `updated_by_client`, so each
  version names who wrote it.
- `memory.history` (MCP) and `GET …/memories/{id}/versions` return every
  version, newest first.

**A replacement is a record with a reason.**

- `memory_supersessions` holds one row per "old is replaced by new". Each
  row carries a **reason**, encrypted like the memory text because it is
  content, plus who did it, through which client (and so which personal
  agent, [ADR 0044](0044-personal-agents.md)), and when.
- The relation is many to many. One new decision can replace three
  findings, and one finding can be split into two.
- The existing `superseded_by` stays as the newest accepted replacement,
  so current readers keep working.
- Rules:
  - The reason is required.
  - Both memories are in the same project.
  - The replacement must be active.
  - A memory cannot replace itself.
  - A replacement that would close a cycle (A replaced by B, which some
    chain already has replacing A) is refused.
  - A superseded memory can no longer be set active again. If the
    replacement was wrong, a newer memory supersedes the replacement and
    says why.
- `memory.lineage` (MCP) and `GET …/memories/{id}/lineage` return the
  connected chain in both directions, with reasons, bounded at 200 links.
  An agent that lands on an old memory sees what holds now and why it
  changed.

**Decisions have a hierarchy: an agent proposes, a person decides.**

- A fact (a note, a finding, a gotcha, a cause) can be superseded by
  anyone who can write memories, agents included, and takes effect at
  once.
- A **decision** can be superseded only by another decision, and only a
  person signed in to the interface makes that take effect. When a token
  supersedes a decision, a personal agent's token included, the
  supersession is recorded as **proposed**. The old decision stays active
  and the lineage shows the pending proposal.
- An edit cannot get around this. A token may change a decision's labels
  (branch, ticket, tags, assignee), but rewriting its title or body, or
  making it something other than a decision, takes a person in the
  interface (`403 needs_person`). Otherwise an agent could turn "use MySQL"
  into "use Postgres" in place. Archiving a decision, or bringing an
  archived one back, takes a person for the same reason: it takes the
  decision out of force, or puts it back.
- A person accepts or rejects the proposal in the interface
  (`POST …/memories/supersessions/{id}/accept` and `…/reject`).
- Nothing about a proposal is deleted either. A rejected one stays in the
  lineage with who rejected it, and a rejection can carry a note.

**Exports carry it.** A project export writes the versions of each memory
and a `memory_lineage.json`, and an import restores both. An archive from
an earlier build, which has neither, still imports.

## Consequences

- "What did we think on the 15th, and what changed it?" has an answer for
  every memory, and no one can remove the answer by accident.
- Storage grows with edits. Versions are charged to the namespace quota,
  so a project that edits a lot sees it there. Reasons are small and are
  not charged.
- Replacing a decision through an agent takes a person's click. That is
  the point: a team's decisions do not change because an agent read some
  code.
- Not done yet, and the next step: signals that a memory may be stale
  (unverified for a long time, a newer decision on the same ticket, a
  closed ticket), `memory.confirm` to say "still true", and a curator
  agent working through what nobody confirmed. Those decide nothing by
  themselves. They feed the supersessions this ADR records.
