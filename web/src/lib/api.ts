/**
 * The one place that talks to the server.
 *
 * Two rules hold everywhere below.
 *
 * A failure keeps its shape. The server distinguishes "you may not",
 * "it is not there", "someone changed it first" and "you are going too fast",
 * and each calls for a different thing from the reader — so they arrive here
 * as distinct kinds rather than collapsing into one `Error("request failed")`.
 * Rendering a 403 as an empty list, which is the easiest mistake in this
 * layer, tells someone their project is empty when it is in fact not theirs.
 *
 * Nothing is invented. If the backend cannot do a thing, this file has no
 * function for it — a stub that resolves optimistically would move the lie
 * from the API into the UI, where it is harder to find.
 */

export type ApiErrorKind =
  | "unauthorized"
  | "forbidden"
  | "not_found"
  | "conflict"
  | "rate_limited"
  | "quota_exceeded"
  | "unavailable"
  | "server"
  | "network";

export class ApiError extends Error {
  readonly kind: ApiErrorKind;
  readonly status: number;
  readonly code: string;

  constructor(kind: ApiErrorKind, status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.kind = kind;
    this.status = status;
    this.code = code;
  }
}

function kindFor(status: number, code: string): ApiErrorKind {
  switch (status) {
    case 401:
      return "unauthorized";
    case 403:
      return "forbidden";
    case 404:
      return "not_found";
    case 409:
      // Both an optimistic-concurrency conflict and "another client claimed
      // this first" land here. The code distinguishes them for callers that
      // care; both mean "re-read before you act", which is why they share a
      // kind.
      return "conflict";
    case 429:
      return "rate_limited";
    // The namespace is full (docs/adr/0021). Its own kind because the
    // remedy is the reader's — delete something, or ask for room — and a
    // generic server error would tell them to retry, which cannot help.
    case 507:
      return "quota_exceeded";
    case 503:
      return "unavailable";
    default:
      return code === "overloaded" ? "unavailable" : "server";
  }
}

/**
 * The header that makes cookie authentication safe (docs/adr/0019).
 *
 * A cross-site <form> cannot set a custom header, and a cross-origin fetch
 * that tries is stopped by the preflight — no CORS middleware answers one,
 * because the SPA is served from the same origin as the API by the same
 * binary. The server refuses any cookie-authenticated request without it, so
 * it is sent on every request rather than remembered per call site.
 */
const CSRF_HEADER = "X-Requested-With";
const CSRF_VALUE = "cc-web";

/**
 * There is no token in browser storage, and that is the point.
 *
 * The session lives in an HttpOnly cookie the page cannot read, so an XSS in
 * this SPA cannot lift a credential out of it. What this module used to do —
 * keep the pasted PAT in localStorage and attach it to every request — meant
 * one injection handed over a long-lived and often non-expiring token, with
 * nothing to tell its owner it had happened.
 *
 * A PAT is still a way to sign IN: it is posted once to /v1/auth/token,
 * exchanged for a session, and never stored here.
 */

type Options = {
  method?: string;
  /** Serialized as JSON. */
  body?: unknown;
  /**
   * Sent verbatim, with no Content-Type of ours. Artifact content is bytes
   * the caller already has; wrapping it in JSON would change what is stored.
   */
  rawBody?: string;
  signal?: AbortSignal;
};

/**
 * One request, with the session cookie attached and failures classified.
 *
 * Returns the raw Response so callers that are not reading JSON — artifact
 * content is application/octet-stream with its version in a header — get the
 * same auth, the same error classification and the same network handling
 * instead of reaching for `fetch` themselves.
 */
export async function raw(path: string, opts: Options = {}): Promise<Response> {
  const headers: Record<string, string> = { [CSRF_HEADER]: CSRF_VALUE };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";

  let res: Response;
  try {
    res = await fetch(`/v1${path}`, {
      method: opts.method ?? "GET",
      // Explicit rather than relying on the default: this is the only thing
      // carrying the caller's identity, and a default is a thing that gets
      // changed by someone who does not know that.
      credentials: "same-origin",
      headers,
      body: opts.rawBody ?? (opts.body === undefined ? undefined : JSON.stringify(opts.body)),
      signal: opts.signal,
    });
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === "AbortError") throw cause;
    throw new ApiError("network", 0, "network", "could not reach the server");
  }

  if (!res.ok) throw await toApiError(res);
  return res;
}

/** Reads the server's error envelope, falling back to the status alone. */
async function toApiError(res: Response): Promise<ApiError> {
  let code = "";
  let message = res.statusText;
  const text = await res.text();
  try {
    const parsed = JSON.parse(text) as { error?: { code?: string; message?: string } };
    code = parsed.error?.code ?? "";
    message = parsed.error?.message ?? message;
  } catch {
    // Some endpoints (the MCP mount, a proxy in front) answer in plain
    // text. The status still carries the meaning.
  }
  return new ApiError(kindFor(res.status, code), res.status, code, message);
}

export async function request<T>(path: string, opts: Options = {}): Promise<T> {
  const headers: Record<string, string> = { [CSRF_HEADER]: CSRF_VALUE };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";

  let res: Response;
  try {
    res = await fetch(`/v1${path}`, {
      method: opts.method ?? "GET",
      // Explicit rather than relying on the default: this is the only thing
      // carrying the caller's identity, and a default is a thing that gets
      // changed by someone who does not know that.
      credentials: "same-origin",
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      signal: opts.signal,
    });
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === "AbortError") throw cause;
    throw new ApiError("network", 0, "network", "could not reach the server");
  }

  if (!res.ok) throw await toApiError(res);
  if (res.status === 204) return undefined as T;

  const text = await res.text();
  return text ? (JSON.parse(text) as T) : (undefined as T);
}

/** The `{items, next_cursor}` envelope every growing list returns. */
export type Page<T> = { items: T[]; next_cursor?: string };

export function withQuery(path: string, params: Record<string, string | number | undefined>) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== "") q.set(k, String(v));
  }
  const s = q.toString();
  return s ? `${path}?${s}` : path;
}

// ---------------------------------------------------------------- resources
//
// Every shape below was read off the handler that produces it
// (adapters/http/*.go), not inferred from the domain types. They differ: a
// handler flattens `namespace/slug` onto the project, omits a field rather
// than sending null, and returns a bare array where the domain paginates.
//
// Which lists are paginated is also a property of the handler, not of the
// concept. `writeList` in adapters/http/paging.go marks the paged ones;
// everything else returns an array because it is bounded by something other
// than how much data the system holds — how many projects a person was added
// to, how many roles a project has.

/**
 * A way to sign in that this installation actually offers.
 *
 * A list rather than a set of booleans because directory providers append to
 * it: each configured one arrives with its own id and display name. The
 * sign-in screen renders exactly what is here, which is the UI's standing
 * rule — never offer a control for a capability the backend lacks — applied
 * to the one screen that was breaking it.
 */
/** One step of a passkey ceremony: its id and the options for the browser. */
export type PasskeyCeremony = { ceremony: string; options: unknown };

export type Passkey = {
  id: string;
  name: string;
  created_at: string;
  last_used_at: string | null;
  /** Backed up, e.g. in a password manager, rather than bound to one device. */
  synced: boolean;
};

export type AuthMethod = {
  kind: "password" | "token" | "ldap" | "oidc" | "passkey";
  id?: string;
  label?: string;
};

/**
 * One row of "is anything waiting on me", across every project.
 *
 * Shaped by the handler (adapters/http/me.go), not by the domain type: the
 * project arrives as a `namespace/slug` **path** rather than an object, and
 * the summary is already resolved into the row — `handoffs/current` returns a
 * body and this read does the same work server-side so the browser does not
 * have to ask twice per project.
 *
 * There is no project *name* here, which is deliberate on the server's part:
 * a cross-project read should not join a table it does not need. The screen
 * joins it against /me/projects, which it already loads.
 */
export type WaitingHandoff = {
  /** "namespace/slug". */
  project: string;
  role: string;
  id: string;
  status: string;
  created_at: string;
  claimed_at?: string;
  summary: string;
};

export type Session = {
  id: string;
  created_at: string;
  last_used_at: string | null;
  expires_at: string | null;
  /** The session making this request, so the screen can say "this browser". */
  current: boolean;
};

export type Me = {
  principal_id: string;
  kind: "user" | "service";
  /** Set for a user principal. */
  email?: string;
  display_name?: string;
  /** Set for a service principal instead of email/display_name. */
  name?: string;
  is_installation_admin: boolean;
  /**
   * Whether this account can sign in with a password.
   *
   * It separates two states that look identical in a form: changing a
   * password, which must ask for the current one, and setting a first one,
   * which cannot ask for something that does not exist.
   */
  has_password: boolean;
  /** A temporary password an administrator set must be replaced first (docs/adr/0041). */
  must_change_password?: boolean;
  /** How this browser session began; absent for a token (docs/adr/0046). */
  signed_in_with?: "password" | "passkey" | "ldap" | "oidc" | "setup" | "token";
  /**
   * Whether this session may do what only a person may: approve, accept,
   * delete. A session from an access token may not.
   */
  signed_in_as_person: boolean;
};

/** What to call a principal on screen, whichever kind it is. */
export function principalName(me: Me | null | undefined): string {
  return me?.display_name || me?.name || me?.email || "";
}

export type MyProject = {
  namespace: string;
  slug: string;
  name: string;
  visibility: string;
  role: string;
};

export type MyOrganization = { id: string; name: string; role: string };

export type Project = {
  id: string;
  namespace: string;
  slug: string;
  name: string;
  visibility: string;
};

export type Member = {
  principal_id: string;
  role: string;
  created_at: string;
  email?: string;
  display_name?: string;
};

export type OrganizationMember = {
  user_id: string;
  role: string;
  created_at: string;
  /** Joined from the users row, so a membership can be shown as a person. */
  email?: string;
  display_name?: string;
};

export type Handoff = {
  id: string;
  source_session_id?: string;
  status: string;
  created_at: string;
  claimed_at?: string;
  claimed_by_principal?: string;
  claimed_by_client?: string;
  closed_at?: string;
  closed_by_principal?: string;
  closed_by_client?: string;
};

/** The body is only present on a single-handoff read, never in a list. */
export type HandoffDetail = Handoff & {
  summary: string;
  completed_work: string;
  next_actions: string;
  referenced_artifacts?: string[];
};

/**
 * The aggregated bootstrap read model — what an agent is handed when it
 * starts on a project.
 *
 * The server's own read model is the wire format here: the Go type carries
 * the JSON tags and the adapter writes it straight out, so a second shape
 * mirroring it field for field would only be a place for the two to drift.
 */
/** A project scheduled for deletion, as its OWNERs see it (docs/adr/0036). */
export type PendingDeletion = {
  id: string;
  project: string;
  name: string;
  requested_at: string;
  requested_by: string;
  purge_after: string;
};

export type ContextPack = {
  project: { id: string; path: string; name: string };
  role: string;
  capabilities: string[];
  handoff?: {
    id: string;
    status: string;
    created_at: string;
    claimed_at?: string;
    summary: string;
    completed_work: string;
    next_actions: string;
  };
  artifacts: {
    logical_path: string;
    version: number;
    content_hash: string;
    size_bytes: number;
    updated_at: string;
    content: string;
    /** The manifest's reason for this file (docs/adr/0034). */
    why?: string;
    /** Content stops at the manifest's max_bytes; size_bytes is the whole file. */
    truncated?: boolean;
  }[];
  skills: {
    binding_id: string;
    skill_id: string;
    skill_version_id: string;
    name: string;
    version: number;
    scope: string;
    trust_status: string;
    /** Size of the skill's text, carried or not. */
    size_bytes: number;
    /** Only when asked for with ?skill_content=true. */
    content?: string;
  }[];
  events: {
    recent: { type: string; resource_type: string; resource_id?: string }[];
    next_cursor?: string;
  };
  /** What the pack cost, and — the point of it — what it left out. */
  budget: {
    limit_bytes: number;
    used_bytes: number;
    truncated: { kind: string; ref: string; size_bytes?: number; reason: string }[];
  };
  assembled_at: string;
};

export type Artifact = {
  logical_path: string;
  content_type: string;
  current_version: number;
};

export type ArtifactVersion = {
  version: number;
  content_hash: string;
  size_bytes: number;
};

export type SecretReference = { reference: string; name: string };

export type GateBinding = {
  id: string;
  scope: string;
  scope_ref?: string;
  gate_name: string;
  hook: string;
  enabled: boolean;
  config: unknown;
};

export type SkillBinding = {
  id: string;
  scope: string;
  scope_ref?: string;
  skill_id: string;
  skill_version_id: string;
  pinned: boolean;
  managed: boolean;
  overridable: boolean;
};

export type SkillVersion = {
  id: string;
  skill_id: string;
  version: number;
  checksum: string;
  declared_capabilities: string[];
  trust_status: string;
};

export type CatalogEntry = {
  skill_id: string;
  name: string;
  author?: string;
  origin?: string;
  scope: string;
  scope_ref?: string;
  latest_version_id: string;
  latest_version: number;
  latest_checksum: string;
  trust_status: string;
};

/**
 * A version plus its bytes.
 *
 * Extends SkillVersion because the Go response embeds skillVersionResponse,
 * and embedding flattens into the same JSON object — `checksum` and
 * `declared_capabilities` arrive alongside `content`, not nested under it.
 */
export type SkillContent = SkillVersion & {
  skill_name: string;
  skill_author?: string;
  skill_origin?: string;
  content: string;
};

export type AuditRecord = {
  id: number;
  timestamp: string;
  action: string;
  resource_type: string;
  resource_id?: string;
  result: string;
  principal_id?: string;
  actor_email?: string;
};

export type EventRecord = {
  seq: number;
  event_id: string;
  type: string;
  resource_type: string;
  resource_id?: string;
  payload_kind: string;
};

export type SecurityEvent = {
  id: number;
  ts: string;
  kind: string;
  principal_id?: string;
  credential_id?: string;
  project_id?: string;
  capability?: string;
  reason: string;
  request_id?: string;
};

export type Conversation = { id: string; created_by_principal: string; created_at: string };

export type ExternalSession = {
  id: string;
  conversation_id: string;
  provider: string;
  client: string;
  provider_session_id: string;
  parent_external_session_id?: string;
  relation: string;
  started_at: string;
};

export type HistoryObject = {
  id: string;
  external_session_id: string;
  type: string;
  derived_from?: string;
  content_hash: string;
  /** Base64. History bodies are opaque bytes on the wire — see decodeHistory. */
  content: string;
  created_at: string;
};

/**
 * History content travels base64-encoded, because a history object is
 * whatever a client recorded and need not be text at all. Decoding can
 * therefore fail on something that is not UTF-8, and that is a fact about
 * the object rather than an error to throw at the reader.
 */
export function decodeHistory(base64: string): string | null {
  try {
    const bytes = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return null;
  }
}

export type LineageEdge = { from_id: string; to_id: string; kind: string };

export type Credential = {
  id: string;
  client_type: string;
  created_at: string;
  last_used_at?: string;
  expires_at?: string;
  revoked_at?: string;
};

/** The raw token is in this response and nowhere else, ever again. */
/** A named token that acts as you (docs/adr/0044). */
export type PersonalAgent = {
  id: string;
  name: string;
  created_at: string;
  last_used_at?: string;
  expires_at?: string;
};

/** The answer to creating one: the only time its token is ever sent. */
export type CreatedPersonalAgent = PersonalAgent & { token: string };

export type IssuedToken = {
  token: string;
  credential_id: string;
  client_type: string;
  expires_at?: string;
};

export type InstallationUser = {
  id: string;
  email: string;
  display_name: string;
  created_at: string;
  /**
   * Who this user ACTS AS, which is a different id from `id`.
   *
   * An organization membership is keyed by the user; a project membership by
   * the principal. Sending one where the other is expected produces a
   * foreign-key error nobody can read, so both travel together. Absent on
   * the response to creating a user.
   */
  principal_id?: string;
};

export type ServicePrincipal = {
  id: string;
  name: string;
  description?: string;
  created_at: string;
  /** The principal this agent acts as — see InstallationUser.principal_id. */
  principal_id?: string;
  /**
   * Who registered this agent, already resolved to a person.
   *
   * Absent when nobody is recorded: an agent registered before the column
   * existed, or one whose registrar has since been deleted. The screen says
   * so rather than printing a blank — and it must not say "owner", because
   * this grants the agent nothing. An agent's access comes from its own
   * project memberships.
   */
  created_by?: string;
  created_by_email?: string;
  created_by_name?: string;
};

/**
 * What the installation holds, in cardinalities.
 *
 * Counts and one byte total, never a row-level value. That is what makes it
 * available at all: an installation admin is not a member of every project
 * and cannot read project content, so a field naming a path or a summary
 * would widen that boundary rather than report on it
 * (migrations/000024).
 */
export type InstallationStats = {
  scale: { projects: number; organizations: number; users: number; service_principals: number };
  content: {
    artifacts: number;
    artifact_versions: number;
    /** Logical size of every version written — not disk usage. */
    stored_bytes: number;
    secrets: number;
    conversations: number;
    history_objects: number;
  };
  coordination: {
    handoffs_open: number;
    handoffs_claimed: number;
    handoffs_closed: number;
    skills: number;
    skill_versions: number;
    skill_bindings: number;
    gate_bindings: number;
  };
  activity: {
    events: number;
    audit_records: number;
    security_events: number;
    newest_activity?: string;
    oldest_project?: string;
  };
  credentials: { active: number; revoked: number; expired: number; used_last_7_days: number };
};

/**
 * Usage per UTC week (oldest first, empty weeks included) and the handoff
 * loop over the installation's life — counts and durations only, never who
 * (migrations/000028). A duration is absent when there was nothing to take
 * a median of, which is not the same as zero.
 */
/**
 * Plans, phases and presence (adapters/http/plans.go, docs/adr/0022). People
 * travel as ids plus a `people` map on the reads that name them.
 */
export type ItemStatus = "open" | "in_progress" | "done" | "blocked" | "skipped";
export type ItemKind = "task" | "check";
export type PlanStatus = "draft" | "active" | "done" | "abandoned";
export type PhaseStatus = "planned" | "active" | "done";

export type Effort = {
  seconds: number;
  tokens_in: number;
  tokens_out: number;
  /** Billed apart from fresh input: reading the cache is cheaper, writing dearer. */
  cache_read_tokens: number;
  cache_write_tokens: number;
  /** The part of cache_write_tokens written to the one-hour cache, billed dearer; not a fifth kind. */
  cache_write_1h_tokens: number;
  /** The same four counts by model; "" is "not stated". Adds up to the totals. */
  models?: ModelTokens[];
  /** Absent when the server has no price table or nothing to price. */
  cost_estimate?: CostEstimate;
};
export type ModelTokens = {
  model: string;
  tokens_in: number;
  tokens_out: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  /** The part of cache_write_tokens written to the one-hour cache, billed dearer; not a fifth kind. */
  cache_write_1h_tokens: number;
  /** null: this model has no price in the operator's table — not zero. */
  estimated_cost: number | null;
};
/** What the tokens would have cost at the operator's prices. Never "spent". */
export type CostEstimate = {
  currency: string;
  prices_as_of?: string;
  amount: number;
  /** Models whose tokens `amount` leaves out. */
  unpriced_models: string[];
};
export type Counts = {
  open: number;
  in_progress: number;
  done: number;
  blocked: number;
  skipped: number;
};

export type PlanItem = {
  id: string;
  plan_id: string;
  position: number;
  kind: ItemKind;
  status: ItemStatus;
  text: string;
  note?: string;
  assignee?: string;
  updated_by?: string;
  updated_at: string;
  completed_at?: string;
  effort: Effort;
};

export type Plan = {
  id: string;
  phase_id?: string;
  status: PlanStatus;
  version: number;
  title: string;
  body: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  items: PlanItem[];
};

export type Phase = {
  id: string;
  position: number;
  status: PhaseStatus;
  title: string;
  goal: string;
  counts: Counts;
  effort: Effort;
};

export type PlanSummary = {
  id: string;
  phase_id?: string;
  status: PlanStatus;
  title: string;
  created_by: string;
  updated_at: string;
  counts: Counts;
  effort: Effort;
};

export type Presence = {
  client_id: string;
  client_type: string;
  /** The personal agent acting for principal_id, when the client is one. */
  agent_name?: string;
  principal_id: string;
  you: boolean;
  project: string;
  plan_id?: string;
  plan_title?: string;
  item_id?: string;
  item_text?: string;
  activity?: string;
  since: string;
  last_seen: string;
  idle: boolean;
};

export type Person = { kind: "user" | "service"; name: string };

/**
 * A message from a person to an agent (adapters/http/messages.go,
 * docs/adr/0032). `audience` says how it was addressed: one session, every
 * session of a principal, or everyone working on the project.
 */
export type AgentMessage = {
  id: string;
  from: string;
  audience: "session" | "principal" | "project";
  to_principal?: string;
  to_client?: string;
  body: string;
  created_at: string;
  expires_at: string;
  expired: boolean;
  deliveries: {
    client_id: string;
    client_type: string;
    principal_id: string;
    delivered_at: string;
    acked_at?: string;
  }[];
};

export type AgentMessagePage = Page<AgentMessage> & { people: Record<string, Person> };

export type Board = {
  phases: Phase[];
  plans: PlanSummary[];
  in_progress: { plan_title: string; item: PlanItem }[];
  blocked: { plan_title: string; item: PlanItem }[];
  presence: Presence[];
  people: Record<string, Person>;
};

export type PlanHit = {
  plan_id: string;
  plan_title: string;
  plan_status: PlanStatus;
  item_id?: string;
  text: string;
  status: string;
};

/**
 * One project's work in numbers (`GET /me/projects/overview`, or
 * `…/plans/overview` for one project). `done_per_day` holds one count per UTC
 * day starting at the answer's `from`, the last being today.
 */
export type ProjectOverview = {
  project: string;
  name: string;
  role: string;
  counts: Counts;
  done_per_day: number[];
  last_activity?: string;
};
export type Overview = { from: string; days: number; items: ProjectOverview[] };

/** A hit from `GET /me/plans/search`: a PlanHit that names its project. */
export type MyPlanHit = PlanHit & { project: string; project_name: string };

/**
 * Memories (adapters/http/memories.go, docs/adr/0025). Title and body are
 * encrypted on the server; the rest is plaintext metadata a screen filters
 * by. Optional strings are absent, not empty, when unset.
 */
export type MemoryKind = "decision" | "finding" | "gotcha" | "note" | "status" | "other";
export type MemoryStatus = "active" | "superseded" | "archived";

/** One "old is replaced by new, because …" (docs/adr/0045). */
export type Supersession = {
  id: string;
  old: string;
  new: string;
  status: "proposed" | "accepted" | "rejected";
  /** Absent only for a replacement recorded before reasons were kept. */
  reason?: string;
  created_by?: string;
  created_by_agent?: string;
  created_at: string;
  decided_by?: string;
  decided_at?: string;
  note?: string;
};

export type MemoryLineage = {
  memories: {
    id: string;
    kind: string;
    status: string;
    title: string;
    created_by: string;
    created_at: string;
  }[];
  links: Supersession[];
  truncated: boolean;
  people: Record<string, Person>;
};

export type MemoryVersion = {
  version: number;
  current?: boolean;
  kind: string;
  title: string;
  body: string;
  branch?: string;
  ticket_key?: string;
  tags: string[];
  written_by?: string;
  written_by_agent?: string;
  written_at: string;
};

export type Memory = {
  id: string;
  kind: MemoryKind;
  status: MemoryStatus;
  version: number;
  title: string;
  /** Markdown source. Empty on a search hit, where `snippet` stands in. */
  body: string;
  branch?: string;
  ticket_key?: string;
  /** Validated http(s) on the server; checked again before it becomes a link. */
  ticket_url?: string;
  tags: string[];
  assignee?: string;
  plan_id?: string;
  plan_item_id?: string;
  superseded_by?: string;
  created_by: string;
  /** The personal agent that wrote it for created_by, when one did. */
  created_by_agent?: string;
  created_at: string;
  updated_at: string;
};

export type MemoryHit = Memory & {
  /** Set only on `GET /me/memories/search`. */
  project?: string;
  project_name?: string;
  /** "semantic": found by meaning, not by the words (docs/adr/0028). */
  match: "title" | "body" | "semantic";
  snippet: string;
  /** Similarity or fused rank score; absent on a text hit. */
  score?: number;
};

/**
 * How a search ranks (docs/adr/0028). The server lists the modes it can
 * answer in the facets; "semantic" and "hybrid" exist only where an operator
 * configured an embedding provider.
 */
export type SearchMode = "text" | "semantic" | "hybrid";

export type MemorySearchResult = {
  items: MemoryHit[];
  truncated: boolean;
  /** The mode that answered, after the server's default was applied. */
  mode: SearchMode;
  /** A hybrid search fell back to words because the provider failed. */
  degraded?: boolean;
  people: Record<string, Person>;
};

/** Metadata filters, as the list and search endpoints read them. */
export type MemoryFilter = {
  kind?: MemoryKind;
  branch?: string;
  ticket?: string;
  tag?: string;
  assignee?: string;
  /** Absent means active only; "any" means every status. */
  status?: MemoryStatus | "any";
};

/** The values the project's active memories use: what the filters offer. */
export type MemoryFacets = {
  kinds: MemoryKind[];
  branches: string[];
  tickets: string[];
  tags: string[];
  assignees: string[];
  people: Record<string, Person>;
  search_modes: SearchMode[];
  default_search_mode: SearchMode;
};

export type NewMemory = {
  kind: MemoryKind;
  title: string;
  body: string;
  branch?: string;
  ticket_key?: string;
  ticket_url?: string;
  tags?: string[];
};

export type MemoryChange = Partial<Omit<NewMemory, "tags">> & {
  expected_version: number;
  tags?: string[];
};

export type ItemChange = {
  status?: ItemStatus;
  text?: string;
  note?: string;
  /** null unassigns; absent leaves the assignee alone. */
  assignee?: string | null;
  /** Moves the item to this 1-based place in its plan; past the end is last. */
  position?: number;
};

/**
 * The idea stack (adapters/http/ideas.go, docs/adr/0026). A list carries
 * titles only; body, proposal and rejection come with the single idea.
 */
export type IdeaStatus = "open" | "claimed" | "proposed" | "accepted" | "rejected" | "withdrawn";
export type IdeaPriority = "low" | "normal" | "high";

export type Idea = {
  id: string;
  status: IdeaStatus;
  priority: IdeaPriority;
  position: number;
  version: number;
  title: string;
  body?: string;
  /** Markdown the planning agent wrote. Rendered as text, never as HTML. */
  proposal?: string;
  rejection?: string;
  branch?: string;
  ticket_key?: string;
  /** http(s) only — the server refuses anything else. */
  ticket_url?: string;
  created_by: string;
  claimed_by?: string;
  claimed_at?: string;
  claim_expires_at?: string;
  claimed_by_you: boolean;
  /** Claimed, but the lease ran out: the next claim takes it. */
  claim_lapsed: boolean;
  proposed_at?: string;
  decided_by?: string;
  decided_at?: string;
  resulting_plan_id?: string;
  created_at: string;
  updated_at: string;
};

export type IdeaWithPeople = Idea & { people: Record<string, Person> };
export type IdeaPage = Page<Idea> & { people: Record<string, Person> };

/**
 * One namespace's storage (adapters/http/storage.go). limit_bytes is what is
 * enforced and is absent when nothing limits the namespace. override and
 * created_at come only with the admin listing.
 */
export type NamespaceStorage = {
  namespace_id: string;
  slug: string;
  kind: "personal" | "organization";
  display_name: string;
  used_bytes: number;
  limit_bytes?: number;
  created_at?: string;
  override?: "default" | "custom" | "unlimited";
};

/**
 * The usage ledger, summed (adapters/http/usage.go, docs/adr/0027). Only the
 * dimensions grouped by are present on a row; "" for model, branch or ticket
 * means "not stated", which is a group of its own.
 */
export type UsageGroup = "project" | "day" | "principal" | "model" | "branch" | "ticket";
export type UsageRow = {
  project_id?: string;
  project_path?: string;
  day?: string;
  principal_id?: string;
  principal_kind?: string;
  principal_name?: string;
  model?: string;
  branch?: string;
  ticket_key?: string;
  seconds: number;
  tokens_in: number;
  tokens_out: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  /** The part of cache_write_tokens written to the one-hour cache, billed dearer; not a fifth kind. */
  cache_write_1h_tokens: number;
  turns: number;
  cost?: number;
};
export type UsageSummary = {
  from: string;
  to: string;
  group: UsageGroup[];
  rows: UsageRow[];
  total: UsageRow;
  currency?: string;
  as_of?: string;
  unpriced?: string[];
  truncated: boolean;
};
export type UsageQuery = { from?: string; to?: string; group?: UsageGroup[] };

/** A pending project invitation (adapters/http/invitations.go). */
export type Invitation = {
  id: string;
  email: string;
  role: "OWNER" | "ADMIN" | "CONTRIBUTOR" | "READER";
  invited_by: string;
  created_at: string;
  expires_at: string;
};

/** What waits in one project's idea stack (GET /me/ideas/counts). */
export type ProjectIdeaCounts = {
  project: string;
  name: string;
  open: number;
  claimed: number;
  lapsed: number;
  proposed: number;
};

function usageParams(q: UsageQuery) {
  return { from: q.from, to: q.to, group: q.group?.join(",") };
}

/** An organization a sign-in rule can grant (adapters/http/signin.go). */
export type SignInOrganization = { id: string; name: string };

/**
 * One entry of the sign-in allowlist (docs/adr/0024): a domain or an address,
 * and the organizations a new account matching it joins.
 */
export type SignInRule = {
  id: string;
  kind: "domain" | "address";
  value: string;
  organizations: SignInOrganization[];
  created_at: string;
};

export type StorageLimit =
  { kind: "default" } | { kind: "unlimited" } | { kind: "custom"; bytes: number };

export type InstallationTrends = {
  weeks: {
    /** A date (YYYY-MM-DD), the week's Monday in UTC — not a timestamp. */
    week_start: string;
    active_users: number;
    active_agents: number;
    projects_created: number;
    handoffs_created: number;
    handoffs_claimed: number;
    handoffs_claimed_by_other_client: number;
    handoffs_closed: number;
    median_seconds_to_claim?: number;
    events: number;
  }[];
  handoff_flow: {
    handoffs: number;
    claimed: number;
    claimed_by_other_client: number;
    stale_open: number;
    median_seconds_to_claim?: number;
    p90_seconds_to_claim?: number;
    median_seconds_claim_to_close?: number;
    projects: number;
    projects_with_takeover: number;
    median_seconds_to_first_takeover?: number;
  };
};

/**
 * Semantic search's configuration and health (GET /installation/embeddings,
 * docs/adr/0028). Absent fields are unset; `configured: false` alone means no
 * provider. `pending` is -1 when the count could not be read.
 */
export type EmbeddingsStatus = {
  configured: boolean;
  provider?: string;
  model?: string;
  endpoint?: string;
  store?: string;
  dimensions?: number;
  /** Absent until the provider has been asked at least once. */
  reachable?: boolean;
  last_success?: string;
  last_error?: string;
  last_error_at?: string;
  queue: number;
  queue_capacity?: number;
  dropped: number;
  pending: number;
  cache_bytes?: number;
  cache_limit_bytes?: number;
};

export type InstallationAdmin = {
  user_id: string;
  role: string;
  granted_by?: string;
  granted_at: string;
};

const project = (ns: string, slug: string) =>
  `/projects/${encodeURIComponent(ns)}/${encodeURIComponent(slug)}`;

export const api = {
  // ---- authentication (docs/adr/0019) ------------------------------------
  //
  // Every one of these but `me` is reachable without a credential, because
  // the screen that calls them is the screen someone has before they have
  // one.
  authMethods: () => request<{ methods: AuthMethod[] }>("/auth/methods"),
  setupStatus: () => request<{ needs_setup: boolean }>("/setup/status"),
  completeSetup: (code: string, email: string, displayName: string, password: string) =>
    request<{ expires_at: string }>("/setup", {
      method: "POST",
      body: { code, email, display_name: displayName, password },
    }),
  signInWithPassword: (email: string, password: string) =>
    request<{ expires_at: string }>("/auth/password", {
      method: "POST",
      body: { email, password },
    }),
  // The PAT is sent once and forgotten; what comes back is a session cookie.
  signInWithToken: (token: string) =>
    request<{ expires_at: string }>("/auth/token", { method: "POST", body: { token } }),
  signOut: () => request<void>("/auth/session", { method: "DELETE" }),
  // Passkeys (docs/adr/0047): a challenge, then the device's signed answer.
  passkeySignInBegin: () =>
    request<PasskeyCeremony>("/auth/passkey/begin", { method: "POST", body: {} }),
  passkeySignInFinish: (ceremony: string, credential: unknown) =>
    request<{ expires_at: string }>("/auth/passkey/finish", {
      method: "POST",
      body: { ceremony, credential },
    }),
  myPasskeys: () => request<Passkey[]>("/me/passkeys"),
  passkeyRegisterBegin: () =>
    request<PasskeyCeremony>("/me/passkeys/begin", { method: "POST", body: {} }),
  passkeyRegisterFinish: (ceremony: string, name: string, credential: unknown) =>
    request<Passkey>("/me/passkeys", { method: "POST", body: { ceremony, name, credential } }),
  deletePasskey: (id: string) => request<void>(`/me/passkeys/${id}`, { method: "DELETE" }),

  /** The running version and, when the check is on, the newest release (docs/adr/0043). */
  installationVersion: () =>
    request<{
      current: string;
      update_check: boolean;
      latest?: string;
      url?: string;
      update_available: boolean;
      checked_at?: string;
    }>("/installation/version"),
  /** Deletes the caller's own account (docs/adr/0042); `confirm` is its email. */
  deleteAccount: (confirm: string) => request<void>("/me", { method: "DELETE", body: { confirm } }),
  changePassword: (currentPassword: string, newPassword: string) =>
    request<void>("/me/password", {
      method: "PUT",
      body: { current_password: currentPassword, new_password: newPassword },
    }),
  sessions: () => request<Session[]>("/me/sessions"),
  // The caller's own namespace and their organizations'. An envelope with no
  // cursor: it is bounded by how many organizations someone is in.
  myStorage: () => request<Page<NamespaceStorage>>("/me/storage"),
  revokeSession: (id: string) => request<void>(`/me/sessions/${id}`, { method: "DELETE" }),

  me: () => request<Me>("/me"),
  myProjects: () => request<MyProject[]>("/me/projects"),
  myProjectsOverview: (days?: number) =>
    request<Overview>(withQuery("/me/projects/overview", { days })),
  projectOverview: (ns: string, slug: string, days?: number) =>
    request<Overview>(withQuery(`${project(ns, slug)}/plans/overview`, { days })),
  myOrganizations: () => request<MyOrganization[]>("/me/organizations"),
  // One request for every project, instead of one request per project.
  myHandoffs: () => request<WaitingHandoff[]>("/me/handoffs"),

  tokens: () => request<Credential[]>("/me/tokens"),
  issueToken: (clientType: string, expiresInSeconds?: number) =>
    request<IssuedToken>("/me/tokens", {
      method: "POST",
      body: { client_type: clientType, expires_in_seconds: expiresInSeconds ?? null },
    }),
  revokeToken: (id: string) => request<void>(`/me/tokens/${id}`, { method: "DELETE" }),

  personalAgents: () => request<{ items: PersonalAgent[] }>("/me/agents"),
  createPersonalAgent: (name: string, expiresInSeconds?: number) =>
    request<CreatedPersonalAgent>("/me/agents", {
      method: "POST",
      body: { name, expires_in_seconds: expiresInSeconds ?? null },
    }),
  revokePersonalAgent: (id: string) => request<void>(`/me/agents/${id}`, { method: "DELETE" }),

  createProject: (path: string, name: string) =>
    request<Project>("/projects", { method: "POST", body: { project: path, name } }),
  project: (ns: string, slug: string) => request<Project>(project(ns, slug)),

  members: (ns: string, slug: string) => request<Member[]>(`${project(ns, slug)}/members`),
  addMember: (ns: string, slug: string, principalID: string, role: string) =>
    request<Member>(`${project(ns, slug)}/members`, {
      method: "POST",
      body: { principal_id: principalID, role },
    }),
  /** Schedules the project for deletion (docs/adr/0036); `confirm` is its path. */
  deleteProject: (ns: string, slug: string, confirm: string) =>
    request<{ project: string; purge_after: string }>(`${project(ns, slug)}/`, {
      method: "DELETE",
      body: { confirm },
    }),
  /** The caller's own projects that wait for purge; nothing else lists them. */
  pendingDeletions: () => request<{ items: PendingDeletion[] }>("/me/projects/pending-deletion"),
  cancelDeletion: (projectID: string) =>
    request<void>(`/me/projects/pending-deletion/${projectID}/cancel`, { method: "POST" }),
  /** The whole project as a .tar.gz archive (docs/adr/0035). OWNER and ADMIN. */
  exportProject: async (ns: string, slug: string): Promise<{ blob: Blob; filename: string }> => {
    const res = await raw(`${project(ns, slug)}/export`);
    const match = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "");
    return { blob: await res.blob(), filename: match?.[1] ?? `${slug}.ccproject.tar.gz` };
  },
  setMemberRole: (ns: string, slug: string, principalID: string, role: string) =>
    request<void>(`${project(ns, slug)}/members/${principalID}`, {
      method: "PATCH",
      body: { role },
    }),
  /** Your own principal id leaves the project. */
  removeMember: (ns: string, slug: string, principalID: string) =>
    request<void>(`${project(ns, slug)}/members/${principalID}`, { method: "DELETE" }),

  contextPack: (ns: string, slug: string, opts: { budget?: number; eventLimit?: number } = {}) =>
    request<ContextPack>(
      withQuery(`${project(ns, slug)}/context`, {
        budget: opts.budget,
        event_limit: opts.eventLimit,
      }),
    ),

  artifacts: (ns: string, slug: string, cursor?: string, limit?: number) =>
    request<Page<Artifact>>(withQuery(`${project(ns, slug)}/artifacts`, { cursor, limit })),
  /**
   * Writes a new version.
   *
   * `expectedVersion` is the version the editor was opened on, and 0 for a
   * path that does not exist yet. The server refuses with a 409 when someone
   * else wrote in between — that refusal is the whole point: without it a
   * save would silently discard their work.
   *
   * The body is raw bytes, not JSON, so it does not go through request<T>.
   */
  writeArtifact: async (
    ns: string,
    slug: string,
    path: string,
    content: string,
    contentType: string,
    expectedVersion: number,
  ) => {
    const res = await raw(
      withQuery(`${project(ns, slug)}/artifacts/content`, {
        path,
        content_type: contentType,
        expected_version: expectedVersion,
      }),
      { method: "PUT", rawBody: content },
    );
    return (await res.json()) as ArtifactVersion;
  },
  deleteArtifact: (ns: string, slug: string, path: string) =>
    request<void>(withQuery(`${project(ns, slug)}/artifacts/content`, { path }), {
      method: "DELETE",
    }),
  artifactHistory: (ns: string, slug: string, path: string) =>
    request<ArtifactVersion[]>(withQuery(`${project(ns, slug)}/artifacts/history`, { path })),
  artifactStat: (ns: string, slug: string, path: string) =>
    request<Artifact>(withQuery(`${project(ns, slug)}/artifacts/stat`, { path })),
  // Content is served as application/octet-stream with the version in a
  // header, so it does not go through request<T>'s JSON path.
  artifactContent: async (ns: string, slug: string, path: string, version?: number) => {
    const res = await raw(withQuery(`${project(ns, slug)}/artifacts/content`, { path, version }));
    return {
      version: Number(res.headers.get("X-Artifact-Version") ?? 0),
      hash: res.headers.get("X-Content-Hash") ?? "",
      text: await res.text(),
    };
  },

  handoffs: (ns: string, slug: string, cursor?: string, limit?: number) =>
    request<Page<Handoff>>(withQuery(`${project(ns, slug)}/handoffs`, { cursor, limit })),
  currentHandoff: (ns: string, slug: string) =>
    request<HandoffDetail>(`${project(ns, slug)}/handoffs/current`),
  handoff: (ns: string, slug: string, id: string) =>
    request<HandoffDetail>(`${project(ns, slug)}/handoffs/${id}`),
  createHandoff: (
    ns: string,
    slug: string,
    body: { summary: string; completed_work: string; next_actions: string },
  ) => request<Handoff>(`${project(ns, slug)}/handoffs`, { method: "POST", body }),
  claimHandoff: (ns: string, slug: string, id: string) =>
    request<Handoff>(`${project(ns, slug)}/handoffs/${id}/claim`, { method: "POST" }),
  closeHandoff: (ns: string, slug: string, id: string) =>
    request<Handoff>(`${project(ns, slug)}/handoffs/${id}/close`, { method: "POST" }),

  secrets: (ns: string, slug: string, cursor?: string, limit?: number) =>
    request<Page<SecretReference>>(withQuery(`${project(ns, slug)}/secrets`, { cursor, limit })),
  createSecret: (ns: string, slug: string, name: string, value: string) =>
    request<SecretReference>(`${project(ns, slug)}/secrets`, {
      method: "POST",
      body: { name, value },
    }),
  deleteSecret: (ns: string, slug: string, name: string) =>
    request<void>(`${project(ns, slug)}/secrets/${encodeURIComponent(name)}`, { method: "DELETE" }),

  planBoard: (ns: string, slug: string) => request<Board>(`${project(ns, slug)}/plans/board`),
  plan: (ns: string, slug: string, id: string) => request<Plan>(`${project(ns, slug)}/plans/${id}`),
  createPlan: (
    ns: string,
    slug: string,
    plan: {
      title: string;
      body?: string;
      phase_id?: string;
      items: { text: string; kind?: ItemKind }[];
    },
  ) => request<Plan>(`${project(ns, slug)}/plans/`, { method: "POST", body: plan }),
  updatePlan: (
    ns: string,
    slug: string,
    id: string,
    change: {
      status?: PlanStatus;
      phase_id?: string | null;
      title?: string;
      body?: string;
      expected_version?: number;
    },
  ) => request<Plan>(`${project(ns, slug)}/plans/${id}`, { method: "PATCH", body: change }),
  deletePlan: (ns: string, slug: string, id: string) =>
    request<void>(`${project(ns, slug)}/plans/${id}`, { method: "DELETE" }),
  addPlanItems: (
    ns: string,
    slug: string,
    id: string,
    items: { text: string; kind?: ItemKind }[],
  ) => request<Plan>(`${project(ns, slug)}/plans/${id}/items`, { method: "POST", body: { items } }),
  updatePlanItem: (ns: string, slug: string, itemID: string, change: ItemChange) =>
    request<PlanItem>(`${project(ns, slug)}/plans/items/${itemID}`, {
      method: "PATCH",
      body: change,
    }),
  // Bare arrays: search is capped on the server, history at 20 per item.
  searchPlans: (ns: string, slug: string, q: string, status?: ItemStatus) =>
    request<PlanHit[]>(withQuery(`${project(ns, slug)}/plans/search`, { q, status })),
  createPhase: (ns: string, slug: string, title: string, goal?: string) =>
    request<Phase>(`${project(ns, slug)}/phases/`, { method: "POST", body: { title, goal } }),
  updatePhase: (
    ns: string,
    slug: string,
    id: string,
    change: { status?: PhaseStatus; title?: string; goal?: string; position?: number },
  ) => request<Phase>(`${project(ns, slug)}/phases/${id}`, { method: "PATCH", body: change }),
  deletePhase: (ns: string, slug: string, id: string) =>
    request<void>(`${project(ns, slug)}/phases/${id}`, { method: "DELETE" }),
  // The browser session is a client too: marking an item as yours puts you
  // on the board like any agent.
  reportPresence: (ns: string, slug: string, itemID?: string, activity?: string) =>
    request<Presence>(`${project(ns, slug)}/plans/presence`, {
      method: "POST",
      body: { item_id: itemID, activity },
    }),
  clearPresence: (ns: string, slug: string) =>
    request<void>(`${project(ns, slug)}/plans/presence`, { method: "DELETE" }),
  myPresence: () => request<{ items: Presence[]; people: Record<string, Person> }>("/me/presence"),
  /** Plan search across every project the caller can read plans in. */
  searchMyPlans: (q: string) =>
    request<{ items: MyPlanHit[]; truncated: boolean }>(withQuery("/me/plans/search", { q })),
  // Server-Sent Events paths, for lib/live.ts. Each stream says only "the
  // board changed"; the reader re-reads it with the calls above.
  planBoardEvents: (ns: string, slug: string) => `${project(ns, slug)}/plans/events`,
  myPresenceEvents: () => "/me/presence/events",

  // Messages to agents mid-work (docs/adr/0032). Only a browser session may
  // send; the board stream announces deliveries and acknowledgements.
  sendAgentMessage: (
    ns: string,
    slug: string,
    msg: { body: string; to_client?: string; to_principal?: string },
  ) => request<AgentMessage>(`${project(ns, slug)}/messages`, { method: "POST", body: msg }),
  sentAgentMessages: (ns: string, slug: string, cursor?: string) =>
    request<AgentMessagePage>(withQuery(`${project(ns, slug)}/messages`, { cursor })),

  // The idea stack. Its changes are announced on the plan board's stream
  // (planBoardEvents), so the Ideas tab holds that one rather than a second.
  ideas: (ns: string, slug: string, statuses: IdeaStatus[], cursor?: string) => {
    // Repeated ?status=, which withQuery cannot spell.
    const q = new URLSearchParams();
    for (const s of statuses) q.append("status", s);
    if (cursor) q.set("cursor", cursor);
    return request<IdeaPage>(`${project(ns, slug)}/ideas/?${q.toString()}`);
  },
  idea: (ns: string, slug: string, id: string) =>
    request<IdeaWithPeople>(`${project(ns, slug)}/ideas/${id}`),
  createIdea: (
    ns: string,
    slug: string,
    idea: { title: string; body?: string; priority?: IdeaPriority },
  ) => request<IdeaWithPeople>(`${project(ns, slug)}/ideas/`, { method: "POST", body: idea }),
  updateIdea: (
    ns: string,
    slug: string,
    id: string,
    change: { priority?: IdeaPriority; position?: number },
  ) =>
    request<IdeaWithPeople>(`${project(ns, slug)}/ideas/${id}`, { method: "PATCH", body: change }),
  acceptIdea: (ns: string, slug: string, id: string) =>
    request<IdeaWithPeople>(`${project(ns, slug)}/ideas/${id}/accept`, { method: "POST" }),
  rejectIdea: (ns: string, slug: string, id: string, reason: string, reopen: boolean) =>
    request<IdeaWithPeople>(`${project(ns, slug)}/ideas/${id}/reject`, {
      method: "POST",
      body: { reason, reopen },
    }),
  withdrawIdea: (ns: string, slug: string, id: string) =>
    request<IdeaWithPeople>(`${project(ns, slug)}/ideas/${id}/withdraw`, { method: "POST" }),
  /** A person freeing an idea an agent holds, without waiting out the lease. */
  releaseIdea: (ns: string, slug: string, id: string) =>
    request<IdeaWithPeople>(`${project(ns, slug)}/ideas/${id}/release`, { method: "POST" }),

  memories: (ns: string, slug: string, filter: MemoryFilter, cursor?: string) =>
    request<Page<Memory> & { people: Record<string, Person> }>(
      withQuery(`${project(ns, slug)}/memories/`, { ...filter, cursor }),
    ),
  memory: (ns: string, slug: string, id: string) =>
    request<Memory>(`${project(ns, slug)}/memories/${id}`),
  memoryFacets: (ns: string, slug: string) =>
    request<MemoryFacets>(`${project(ns, slug)}/memories/facets`),
  searchMemories: (ns: string, slug: string, q: string, filter: MemoryFilter, mode?: SearchMode) =>
    request<MemorySearchResult>(
      withQuery(`${project(ns, slug)}/memories/search`, { q, mode, ...filter }),
    ),
  relatedMemories: (ns: string, slug: string, id: string, limit = 5) =>
    request<MemorySearchResult>(
      withQuery(`${project(ns, slug)}/memories/${id}/related`, { limit: String(limit) }),
    ),
  createMemory: (ns: string, slug: string, memory: NewMemory) =>
    request<Memory>(`${project(ns, slug)}/memories/`, { method: "POST", body: memory }),
  updateMemory: (ns: string, slug: string, id: string, change: MemoryChange) =>
    request<Memory>(`${project(ns, slug)}/memories/${id}`, { method: "PATCH", body: change }),
  setMemoryStatus: (ns: string, slug: string, id: string, status: "active" | "archived") =>
    request<Memory>(`${project(ns, slug)}/memories/${id}/status`, {
      method: "POST",
      body: { status },
    }),
  // Memories are never deleted; they are archived or superseded with a
  // reason (docs/adr/0045).
  supersedeMemory: (ns: string, slug: string, id: string, by: string, reason: string) =>
    request<Supersession>(`${project(ns, slug)}/memories/${id}/supersede`, {
      method: "POST",
      body: { by, reason },
    }),
  decideSupersession: (ns: string, slug: string, id: string, accept: boolean, note?: string) =>
    request<Supersession>(
      `${project(ns, slug)}/memories/supersessions/${id}/${accept ? "accept" : "reject"}`,
      { method: "POST", body: note ? { note } : undefined },
    ),
  memoryLineage: (ns: string, slug: string, id: string) =>
    request<MemoryLineage>(`${project(ns, slug)}/memories/${id}/lineage`),
  memoryVersions: (ns: string, slug: string, id: string) =>
    request<{ items: MemoryVersion[]; people: Record<string, Person> }>(
      `${project(ns, slug)}/memories/${id}/versions`,
    ),

  gateBindings: (ns: string, slug: string) =>
    request<GateBinding[]>(`${project(ns, slug)}/gates/bindings`),
  bindGate: (
    ns: string,
    slug: string,
    body: { scope: string; scope_ref?: string; gate_name: string; hook: string; config?: unknown },
  ) =>
    request<GateBinding>(`${project(ns, slug)}/gates/bindings`, {
      method: "POST",
      body: { ...body, config: body.config ?? null },
    }),
  unbindGate: (ns: string, slug: string, bindingID: string) =>
    request<void>(withQuery(`${project(ns, slug)}/gates/bindings`, { id: bindingID }), {
      method: "DELETE",
    }),

  effectiveSkills: (ns: string, slug: string) =>
    request<SkillBinding[]>(`${project(ns, slug)}/skills/effective`),
  // Install is mounted under a project because that is what authorizes it;
  // `scope`/`scope_ref` say where the binding applies, which can be wider.
  installSkill: (
    ns: string,
    slug: string,
    body: {
      scope: string;
      scope_ref?: string;
      skill_id: string;
      skill_version_id: string;
      managed?: boolean;
      overridable?: boolean;
    },
  ) => request<SkillBinding>(`${project(ns, slug)}/skills/install`, { method: "POST", body }),
  // 204, not the updated binding — re-read the effective set afterwards.
  // Only a binding made at this project's own scope can be pinned; the
  // server refuses an inherited one with a 404 rather than silently doing
  // nothing (internal/skills.Service.setPinned).
  setSkillPinned: (ns: string, slug: string, bindingID: string, pinned: boolean) =>
    request<void>(`${project(ns, slug)}/skills/${pinned ? "pin" : "unpin"}`, {
      method: "POST",
      body: { binding_id: bindingID },
    }),
  // Publishing is mounted at the top level, not under a project: a skill can
  // be published straight onto the installation shelf, and requiring a
  // project in the path would exclude exactly that caller.
  publishSkill: (body: {
    scope: string;
    scope_ref?: string;
    skill_id?: string;
    name: string;
    author: string;
    origin: string;
    content: string;
    declared_capabilities?: string[];
  }) => request<SkillVersion>("/skills", { method: "POST", body }),
  overrideSkill: (
    ns: string,
    slug: string,
    body: {
      skill_id: string;
      skill_version_id: string;
      managed?: boolean;
      overridable?: boolean;
    },
  ) => request<SkillBinding>(`${project(ns, slug)}/skills/override`, { method: "POST", body }),
  promoteSkill: (skillID: string, scope: string, scopeRef?: string) =>
    request<{ skill_id: string; scope: string; scope_ref?: string }>("/skills/promote", {
      method: "POST",
      body: { skill_id: skillID, scope, scope_ref: scopeRef ?? null },
    }),

  conversations: (ns: string, slug: string, cursor?: string) =>
    request<Page<Conversation>>(withQuery(`${project(ns, slug)}/conversations`, { cursor })),
  historyObjects: (ns: string, slug: string, conversationID: string, cursor?: string) =>
    request<Page<HistoryObject>>(
      withQuery(`${project(ns, slug)}/conversations/${conversationID}/objects`, { cursor }),
    ),
  // A bare array: lineage is bounded by the conversation, not by how much
  // data the system holds.
  lineage: (ns: string, slug: string, conversationID: string) =>
    request<LineageEdge[]>(`${project(ns, slug)}/conversations/${conversationID}/lineage`),

  searchSkills: (query?: string, cursor?: string, limit?: number) =>
    request<Page<CatalogEntry>>(withQuery("/skills", { q: query, cursor, limit })),
  skillVersions: (skillID: string, cursor?: string) =>
    request<Page<SkillVersion>>(withQuery(`/skills/${skillID}/versions`, { cursor })),
  /** A person vouches for a skill version (docs/adr/0040). */
  approveSkillVersion: (skillVersionID: string, note: string) =>
    request<void>(`/skills/versions/${skillVersionID}/approve`, { method: "POST", body: { note } }),
  skillVersion: (skillVersionID: string) =>
    request<SkillContent>(`/skills/versions/${skillVersionID}`),

  audit: (ns: string, slug: string, cursor?: string, limit?: number) =>
    request<Page<AuditRecord>>(withQuery(`${project(ns, slug)}/audit`, { cursor, limit })),
  events: (ns: string, slug: string, cursor?: string, limit?: number) =>
    request<Page<EventRecord>>(withQuery(`${project(ns, slug)}/events`, { cursor, limit })),

  createOrganization: (name: string) =>
    request<{ id: string; name: string; created_at: string }>("/organizations", {
      method: "POST",
      body: { name },
    }),
  addOrganizationMember: (id: string, userID: string, role: string) =>
    request<{ organization_id: string; user_id: string; role: string }>(
      `/organizations/${id}/members`,
      { method: "POST", body: { user_id: userID, role } },
    ),
  organizationMembers: (id: string) =>
    request<OrganizationMember[]>(`/organizations/${id}/members`),
  organizationAudit: (id: string, cursor?: string, limit?: number) =>
    request<Page<AuditRecord>>(withQuery(`/organizations/${id}/audit`, { cursor, limit })),

  installationAdmins: () => request<InstallationAdmin[]>("/installation/admins"),
  embeddingsStatus: () => request<EmbeddingsStatus>("/installation/embeddings"),
  installationStats: () => request<InstallationStats>("/installation/stats"),
  installationTrends: (weeks?: number) =>
    request<InstallationTrends>(withQuery("/installation/trends", { weeks })),
  // Every namespace's storage, oldest first. Installation-admin only.
  installationStorage: (cursor?: string, limit?: number) =>
    request<Page<NamespaceStorage>>(withQuery("/installation/storage", { cursor, limit })),
  // Usage across every project the caller reads plans in, or one project.
  myUsage: (q: UsageQuery) => request<UsageSummary>(withQuery("/me/usage/summary", usageParams(q))),
  projectUsage: (ns: string, slug: string, q: UsageQuery) =>
    request<UsageSummary>(withQuery(`${project(ns, slug)}/usage`, usageParams(q))),
  invitations: (ns: string, slug: string) =>
    request<Page<Invitation>>(`${project(ns, slug)}/invitations`),
  invite: (ns: string, slug: string, email: string, role: Invitation["role"]) =>
    request<Invitation>(`${project(ns, slug)}/invitations`, {
      method: "POST",
      body: { email, role },
    }),
  revokeInvitation: (ns: string, slug: string, id: string) =>
    request<void>(`${project(ns, slug)}/invitations/${id}`, { method: "DELETE" }),
  myIdeaCounts: () => request<Page<ProjectIdeaCounts>>("/me/ideas/counts"),
  // The sign-in allowlist. Installation-admin only.
  signInRules: () => request<Page<SignInRule>>("/installation/signin-rules"),
  signInOrganizations: () => request<Page<SignInOrganization>>("/installation/organizations"),
  createSignInRule: (value: string, organizationIDs: string[]) =>
    request<SignInRule>("/installation/signin-rules", {
      method: "POST",
      body: { value, organization_ids: organizationIDs },
    }),
  setSignInRuleOrganizations: (id: string, organizationIDs: string[]) =>
    request<SignInRule>(`/installation/signin-rules/${id}/organizations`, {
      method: "PUT",
      body: { organization_ids: organizationIDs },
    }),
  deleteSignInRule: (id: string) =>
    request<void>(`/installation/signin-rules/${id}`, { method: "DELETE" }),
  // {} puts the namespace back on the server default.
  setStorageLimit: (namespaceID: string, limit: StorageLimit) =>
    request<void>(`/installation/storage/${namespaceID}`, {
      method: "PUT",
      body:
        limit.kind === "custom"
          ? { limit_bytes: limit.bytes }
          : limit.kind === "unlimited"
            ? { unlimited: true }
            : {},
    }),
  // The directory. Installation-admin only, which is why every screen that
  // uses it falls back to a plain id field when the caller is not one.
  users: (cursor?: string, limit?: number) =>
    request<Page<InstallationUser>>(withQuery("/installation/users", { cursor, limit })),
  servicePrincipals: (cursor?: string, limit?: number) =>
    request<Page<ServicePrincipal>>(
      withQuery("/installation/service-principals", { cursor, limit }),
    ),
  securityEvents: (cursor?: string, limit?: number) =>
    request<Page<SecurityEvent>>(withQuery("/installation/security-events", { cursor, limit })),
  credentialsFor: (principalID: string) =>
    request<Credential[]>(`/installation/principals/${principalID}/tokens`),
  // Revoking someone else's credential. Mounted on the credential rather
  // than on the principal because a credential id is unique on its own.
  revokeCredentialFor: (credentialID: string) =>
    request<void>(`/installation/tokens/${credentialID}`, { method: "DELETE" }),
  // password is optional: given, the new person can sign in straight away;
  // omitted, the field is left out of the body entirely rather than sent
  // empty, because "" is a password the server would have to reject.
  createUser: (email: string, displayName: string, password?: string) =>
    request<InstallationUser>("/installation/users", {
      method: "POST",
      body: password
        ? { email, display_name: displayName, password }
        : { email, display_name: displayName },
    }),
  setUserPassword: (userID: string, password: string, revokeCredentials = false) =>
    request<{ revoked_credentials: number }>(`/installation/users/${userID}/password`, {
      method: "PUT",
      body: { password, revoke_credentials: revokeCredentials },
    }),
  // The raw token comes back here and nowhere else, exactly like /me/tokens.
  issueTokenFor: (principalID: string, clientType: string, expiresInSeconds?: number) =>
    request<IssuedToken>(`/installation/principals/${principalID}/tokens`, {
      method: "POST",
      body: { client_type: clientType, expires_in_seconds: expiresInSeconds ?? null },
    }),
  createServicePrincipal: (name: string, description: string) =>
    request<ServicePrincipal>("/installation/service-principals", {
      method: "POST",
      body: { name, description },
    }),
};
