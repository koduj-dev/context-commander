# 0046. Only a sign-in is a person: sessions record how they began

## Status

Accepted, 2026-12-01. Amends [ADR 0026](0026-idea-stack.md),
[ADR 0040](0040-trusted-skill-packages.md) and
[ADR 0044](0044-personal-agents.md), which treat any browser session as
proof that a person is acting, and [ADR 0041](0041-temporary-passwords.md),
whose administrator reset now needs the administrator signed in and can
revoke the person's credentials.

## Context

Some things only a person in the interface may do: approve a skill, accept
an idea, decide about a decision memory, delete an account or a project,
create a personal agent. Each check asked one question: is this request on
a credential of type `session`?

The security review of 2026-12-01 closed two ways a token could get that
type (ADR 0044, amended). A third remained. `POST /v1/auth/token` exchanges a
person's own access token for a session, so the browser does not keep a
long-lived token. But whoever holds the token can make that exchange, and
an agent given a person's plain token (the setup before personal agents)
could then pass every one of those checks. Setting a first password had the
same hole. `PUT /v1/me/password` accepted any credential of a password-less
account, so an agent could give the account a password, sign in with it and
pass for the person. An administrator's token could do the same for any
account through `PUT /v1/installation/users/{id}/password`.

A token cannot show who holds it. Only signing in can: a password, a passkey,
the directory, or single sign-on.

## Decision

**A session records how it began.** `client_credentials.signed_in_with` is
one of `password`, `passkey`, `ldap`, `oidc`, `setup` (the first
administrator, who chose the password a moment ago) or `token`. Migration
000055 adds it, and only a session may carry it. Sessions that already exist
have none and count as not proving a person. They expire within twelve
hours.

**One check, in one place.** `identity.IsPersonSignedIn` asks whether the
credential is a session of this user that began with anything but a token.
Every "only a person" check calls it: skills, ideas, messages, memories,
account and project deletion, retention and personal agents. Before, six
packages each had a private copy of the same query.

**A session from a token still works.** It can read and edit like before.
The interface says it was started from a token, and why approving needs a
real sign-in. It does not accept the invitations waiting for the person's
address (ADR 0030): joining a project is the person's act, so they wait for
the next real sign-in.

**A first password needs the person.** Setting one without knowing a current
password takes a session that proves a person, for example a password-less
account signed in through single sign-on or a passkey. Someone who has only a
token asks an administrator, or an operator runs `ccd user set-password`.
Changing an existing password still needs the current one, from any
credential.

**An administrator's reset needs the administrator.** Setting someone's
password through the administration API, whether resetting it or creating an
account with one, takes the administrator signed in themselves, not their
token. Otherwise an agent holding the token could create an account whose
password it knows, add it to projects and act through it as a person. A reset can also end the person's sessions and
revoke their tokens and personal agents (`revoke_credentials`). That is a
choice and not the default, because the commonest reset is a forgotten
password, and that should not cost someone their agents. The administrator's
own current session is kept.

## Consequences

- An agent holding a person's token can no longer act as that person where a
  person is required, whatever kind of token it holds.
- Someone who reaches the interface only through `ccd bootstrap`'s token now
  runs `ccd user set-password` once before they can approve anything. The
  install guide and quickstart say so.
- After the upgrade, everyone signed in already has to sign in again before
  they can approve anything. Reading and editing keep working.
- Passkeys are the next step. They sign a person in without a password, and
  the `passkey` method is already reserved for them.
