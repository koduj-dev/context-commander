package memories

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/koduj-dev/context-commander/internal/audit"
	"github.com/koduj-dev/context-commander/internal/auth"
	"github.com/koduj-dev/context-commander/internal/crypto"
	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/identity"
)

// Supersession statuses (docs/adr/0045).
const (
	SupersessionProposed = "proposed"
	SupersessionAccepted = "accepted"
	SupersessionRejected = "rejected"
)

// MaxReason bounds a supersession's reason and a rejection's note.
const MaxReason = 2000

// MaxLineageLinks bounds how many links one lineage read returns.
const MaxLineageLinks = 200

var (
	// ErrNeedsPerson: deciding a proposed supersession, or rewriting a
	// decision's words, takes a person signed in to the interface, not a
	// token.
	ErrNeedsPerson = errors.New("memories: only a person signed in to the interface can decide this")
	// ErrAlreadyLinked: the same pair is already proposed or in force.
	ErrAlreadyLinked = errors.New("memories: this replacement is already proposed or in force")
	// ErrNotProposed: the supersession was already accepted or rejected.
	ErrNotProposed = errors.New("memories: this replacement was already decided")
)

// Supersession is one "old is replaced by new, because …".
type Supersession struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Old       uuid.UUID
	New       uuid.UUID
	Status    string
	// Reason is empty only for a replacement carried over from before
	// reasons were kept.
	Reason     string
	CreatedBy  *uuid.UUID
	CreatedVia string // the personal agent's name, when one acted
	CreatedAt  time.Time
	DecidedBy  *uuid.UUID
	DecidedAt  *time.Time
	Note       string
}

// Version is one version of a memory's text and metadata, and who wrote it.
type Version struct {
	Version   int
	Kind      string
	Title     string
	Body      string
	Branch    string
	TicketKey string
	TicketURL string
	Tags      []string
	Assignee  *uuid.UUID
	WrittenBy *uuid.UUID
	// WrittenVia is the personal agent that wrote it, when one did.
	WrittenVia string
	WrittenAt  time.Time
	// Current is set on the version the memory holds now.
	Current bool
}

// LineageMemory is a memory as a lineage shows it: enough to tell which
// is which, without every field.
type LineageMemory struct {
	ID        uuid.UUID
	Kind      string
	Status    string
	Title     string
	CreatedBy uuid.UUID
	CreatedAt time.Time
}

// Lineage is the connected chain of replacements around a memory.
type Lineage struct {
	Memories []LineageMemory
	Links    []Supersession
	// Truncated is set when the chain had more than MaxLineageLinks links.
	Truncated bool
}

func supersessionContext(projectID, id uuid.UUID, resource string) crypto.EncryptionContext {
	return crypto.EncryptionContext{ProjectID: projectID, ResourceType: resource, ResourceID: id, ResourceVersion: 1}
}

func checkReason(field, v string) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > MaxReason {
		return "", invalid("%s is longer than %d characters", field, MaxReason)
	}
	return v, nil
}

// lockPair locks two memories in a fixed order, so two supersessions of
// the same pair in opposite directions cannot deadlock.
func (s *Service) lockPair(ctx context.Context, tx pgx.Tx, projectID, a, b uuid.UUID) (Memory, Memory, error) {
	first, second := a, b
	if strings.Compare(b.String(), a.String()) < 0 {
		first, second = b, a
	}
	m1, err := s.load(ctx, tx, projectID, first, true)
	if err != nil {
		return Memory{}, Memory{}, err
	}
	m2, err := s.load(ctx, tx, projectID, second, true)
	if err != nil {
		return Memory{}, Memory{}, err
	}
	if first == a {
		return m1, m2, nil
	}
	return m2, m1, nil
}

// wouldCycle reports whether replacing oldID by newID closes a loop: some
// chain of proposed or accepted replacements already leads from newID to
// oldID. except is a supersession to leave out (the one being decided).
func wouldCycle(ctx context.Context, tx pgx.Tx, oldID, newID uuid.UUID, except *uuid.UUID) (bool, error) {
	var found bool
	err := tx.QueryRow(ctx,
		`WITH RECURSIVE chain(id) AS (
		   SELECT new_memory FROM memory_supersessions
		   WHERE old_memory = $1 AND status <> 'rejected' AND ($3::uuid IS NULL OR id <> $3)
		   UNION
		   SELECT s.new_memory FROM memory_supersessions s JOIN chain c ON s.old_memory = c.id
		   WHERE s.status <> 'rejected' AND ($3::uuid IS NULL OR s.id <> $3)
		 )
		 SELECT EXISTS (SELECT 1 FROM chain WHERE id = $2)`,
		newID, oldID, except).Scan(&found)
	return found, err
}

// Supersede records that newID replaces oldID, and why. Facts take effect
// at once. A decision may be replaced only by a decision; when a token
// does it — an agent, a personal agent included — it is recorded as
// proposed and the old decision stays in force until a person accepts it
// (docs/adr/0045).
func (s *Service) Supersede(
	ctx context.Context, principalID uuid.UUID, clientID *uuid.UUID, projectID, oldID, newID uuid.UUID, reason string,
) (Supersession, error) {
	if err := s.checkCapability(ctx, principalID, projectID, auth.CapPlanWrite); err != nil {
		return Supersession{}, err
	}
	if oldID == newID {
		return Supersession{}, invalid("a memory cannot supersede itself")
	}
	reason, err := checkReason("reason", reason)
	if err != nil {
		return Supersession{}, err
	}
	if reason == "" {
		return Supersession{}, invalid("say why the memory is replaced: reason is required")
	}
	sp := Supersession{ID: uuid.New(), ProjectID: projectID, Old: oldID, New: newID, Reason: reason, CreatedBy: &principalID}
	err = db.WithPrincipal(ctx, s.pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		oldM, newM, err := s.lockPair(ctx, tx, projectID, oldID, newID)
		if errors.Is(err, ErrNotFound) {
			return invalid("both memories must exist in this project")
		}
		if err != nil {
			return err
		}
		if newM.Status != StatusActive {
			return invalid("the replacement must be active; it is %s", newM.Status)
		}
		if oldM.Status == StatusArchived {
			return invalid("an archived memory is not in force; there is nothing to replace")
		}
		if oldM.Kind == KindDecision && newM.Kind != KindDecision {
			return invalid("a decision can be replaced only by another decision")
		}
		if cyc, err := wouldCycle(ctx, tx, oldID, newID, nil); err != nil {
			return err
		} else if cyc {
			return invalid("this would close a loop: the replacement is itself already replaced, through a chain, by the memory it replaces")
		}
		sp.Status = SupersessionAccepted
		if oldM.Kind == KindDecision {
			person, err := identity.IsPersonSignedIn(ctx, tx, principalID, clientID)
			if err != nil {
				return err
			}
			if !person {
				sp.Status = SupersessionProposed
			}
		}
		ct, nonce, dek, kv, err := s.crypto.Encrypt(ctx, tx, supersessionContext(projectID, sp.ID, "memory_supersession"), []byte(reason))
		if err != nil {
			return fmt.Errorf("encrypt reason: %w", err)
		}
		var decidedAt *time.Time
		if sp.Status == SupersessionAccepted {
			now := time.Now()
			decidedAt, sp.DecidedBy = &now, &principalID
		}
		if _, err := tx.Exec(ctx, `SAVEPOINT supersede`); err != nil {
			return err
		}
		err = tx.QueryRow(ctx,
			`INSERT INTO memory_supersessions (id, project_id, old_memory, new_memory, status, ciphertext, nonce, wrapped_dek,
			   project_key_version, created_by_principal, created_by_client, decided_by_principal, decided_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			 RETURNING created_at, decided_at`,
			sp.ID, projectID, oldID, newID, sp.Status, ct, nonce, dek, kv, principalID, clientID, sp.DecidedBy, decidedAt,
		).Scan(&sp.CreatedAt, &sp.DecidedAt)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			_, _ = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT supersede`)
			return ErrAlreadyLinked
		}
		if err != nil {
			return err
		}
		if sp.Status == SupersessionAccepted {
			if err := markSuperseded(ctx, tx, oldID, newID); err != nil {
				return err
			}
		}
		action := "memory.supersede"
		if sp.Status == SupersessionProposed {
			action = "memory.supersede.propose"
		}
		return audit.Write(ctx, tx, audit.Entry{
			ProjectID: &projectID, PrincipalID: &principalID, ClientID: clientID,
			Action: action, ResourceType: "memory", ResourceID: &oldID, Result: audit.ResultAllow,
		})
	})
	if err != nil {
		return Supersession{}, wrapLineageErr("supersede", err)
	}
	return sp, nil
}

func markSuperseded(ctx context.Context, tx pgx.Tx, oldID, newID uuid.UUID) error {
	_, err := tx.Exec(ctx,
		`UPDATE memories SET status = $2, superseded_by = $3, updated_at = now() WHERE id = $1`,
		oldID, StatusSuperseded, newID)
	return err
}

// Decide accepts or rejects a proposed supersession. A person in the
// interface only: a token proposing and another token accepting would be
// an agent changing a decision by itself.
func (s *Service) Decide(
	ctx context.Context, principalID uuid.UUID, clientID *uuid.UUID, projectID, supersessionID uuid.UUID, accept bool, note string,
) (Supersession, error) {
	if err := s.checkCapability(ctx, principalID, projectID, auth.CapPlanWrite); err != nil {
		return Supersession{}, err
	}
	note, err := checkReason("note", note)
	if err != nil {
		return Supersession{}, err
	}
	var sp Supersession
	err = db.WithPrincipal(ctx, s.pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		person, err := identity.IsPersonSignedIn(ctx, tx, principalID, clientID)
		if err != nil {
			return err
		}
		if !person {
			return ErrNeedsPerson
		}
		var status string
		err = tx.QueryRow(ctx,
			`SELECT old_memory, new_memory, status FROM memory_supersessions WHERE id = $1 AND project_id = $2 FOR UPDATE`,
			supersessionID, projectID).Scan(&sp.Old, &sp.New, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != SupersessionProposed {
			return ErrNotProposed
		}
		sp.ID, sp.ProjectID = supersessionID, projectID
		sp.Status = SupersessionRejected
		if accept {
			sp.Status = SupersessionAccepted
			oldM, newM, err := s.lockPair(ctx, tx, projectID, sp.Old, sp.New)
			if err != nil {
				return err
			}
			if newM.Status != StatusActive {
				return invalid("the replacement is no longer active (%s); reject this proposal instead", newM.Status)
			}
			if oldM.Status == StatusArchived {
				return invalid("the memory it replaces was archived meanwhile; reject this proposal instead")
			}
			if cyc, err := wouldCycle(ctx, tx, sp.Old, sp.New, &supersessionID); err != nil {
				return err
			} else if cyc {
				return invalid("accepting this would close a loop of replacements; reject it instead")
			}
		}
		var noteCT, noteNonce, noteDEK []byte
		var noteKV *int
		if note != "" {
			ct, nonce, dek, kv, err := s.crypto.Encrypt(ctx, tx, supersessionContext(projectID, supersessionID, "memory_supersession_note"), []byte(note))
			if err != nil {
				return fmt.Errorf("encrypt note: %w", err)
			}
			noteCT, noteNonce, noteDEK, noteKV = ct, nonce, dek, &kv
		}
		if err := tx.QueryRow(ctx,
			`UPDATE memory_supersessions SET status = $2, decided_by_principal = $3, decided_at = now(),
			   note_ciphertext = $4, note_nonce = $5, note_wrapped_dek = $6, note_key_version = $7
			 WHERE id = $1 RETURNING decided_at`,
			supersessionID, sp.Status, principalID, noteCT, noteNonce, noteDEK, noteKV,
		).Scan(&sp.DecidedAt); err != nil {
			return err
		}
		sp.DecidedBy, sp.Note = &principalID, note
		if accept {
			if err := markSuperseded(ctx, tx, sp.Old, sp.New); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, audit.Entry{
			ProjectID: &projectID, PrincipalID: &principalID, ClientID: clientID,
			Action:       "memory.supersede." + map[bool]string{true: "accept", false: "reject"}[accept],
			ResourceType: "memory", ResourceID: &sp.Old, Result: audit.ResultAllow,
		})
	})
	if err != nil {
		return Supersession{}, wrapLineageErr("decide", err)
	}
	return sp, nil
}

func wrapLineageErr(op string, err error) error {
	return fmt.Errorf("memories: %s: %w", op, err)
}

// supersessionColumns reads a supersession with its sealed reason and note.
const supersessionColumns = `s.id, s.project_id, s.old_memory, s.new_memory, s.status,
	s.ciphertext, s.nonce, s.wrapped_dek, s.project_key_version,
	s.created_by_principal, COALESCE(c.agent_name, ''), s.created_at, s.decided_by_principal, s.decided_at,
	s.note_ciphertext, s.note_nonce, s.note_wrapped_dek, s.note_key_version`

const supersessionFrom = ` FROM memory_supersessions s LEFT JOIN client_credentials c ON c.id = s.created_by_client`

type sealedSupersession struct {
	Supersession
	reason, note sealedText
}

type sealedText struct {
	ct, nonce, dek []byte
	kv             *int
}

func scanSupersession(r pgx.Row) (sealedSupersession, error) {
	var x sealedSupersession
	err := r.Scan(&x.ID, &x.ProjectID, &x.Old, &x.New, &x.Status,
		&x.reason.ct, &x.reason.nonce, &x.reason.dek, &x.reason.kv,
		&x.CreatedBy, &x.CreatedVia, &x.CreatedAt, &x.DecidedBy, &x.DecidedAt,
		&x.note.ct, &x.note.nonce, &x.note.dek, &x.note.kv)
	return x, err
}

func (s *Service) openText(ctx context.Context, tx pgx.Tx, projectID, id uuid.UUID, resource string, t sealedText) (string, error) {
	if t.ct == nil || t.kv == nil {
		return "", nil
	}
	plain, err := s.crypto.Decrypt(ctx, tx, supersessionContext(projectID, id, resource), t.ct, t.nonce, t.dek, *t.kv)
	if err != nil {
		return "", fmt.Errorf("memories: decrypt %s: %w", resource, err)
	}
	return string(plain), nil
}

// openSupersessions decrypts after the rows are drained: Decrypt reads the
// project key on the same transaction.
func (s *Service) openSupersessions(ctx context.Context, tx pgx.Tx, list []sealedSupersession) ([]Supersession, error) {
	out := make([]Supersession, 0, len(list))
	for _, x := range list {
		var err error
		if x.Reason, err = s.openText(ctx, tx, x.ProjectID, x.ID, "memory_supersession", x.reason); err != nil {
			return nil, err
		}
		if x.Note, err = s.openText(ctx, tx, x.ProjectID, x.ID, "memory_supersession_note", x.note); err != nil {
			return nil, err
		}
		out = append(out, x.Supersession)
	}
	return out, nil
}

func collectSupersessions(rows pgx.Rows) ([]sealedSupersession, error) {
	defer rows.Close()
	var list []sealedSupersession
	for rows.Next() {
		x, err := scanSupersession(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, x)
	}
	return list, rows.Err()
}

// Lineage returns the chain of replacements memoryID belongs to, in both
// directions and every status, with reasons: what it replaced, what
// replaced it, and what replaced those.
func (s *Service) Lineage(ctx context.Context, principalID, projectID, memoryID uuid.UUID) (Lineage, error) {
	if err := s.checkCapability(ctx, principalID, projectID, auth.CapPlanRead); err != nil {
		return Lineage{}, err
	}
	var out Lineage
	err := db.WithPrincipal(ctx, s.pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		if _, err := s.load(ctx, tx, projectID, memoryID, false); err != nil {
			return err
		}
		rows, err := tx.Query(ctx,
			`WITH RECURSIVE component(id) AS (
			   SELECT $1::uuid
			   UNION
			   SELECT CASE WHEN s.old_memory = c.id THEN s.new_memory ELSE s.old_memory END
			   FROM memory_supersessions s JOIN component c ON c.id IN (s.old_memory, s.new_memory)
			   WHERE s.project_id = $2
			 )
			 SELECT `+supersessionColumns+supersessionFrom+`
			 WHERE s.project_id = $2 AND (s.old_memory IN (SELECT id FROM component) OR s.new_memory IN (SELECT id FROM component))
			 ORDER BY s.created_at, s.id LIMIT $3`,
			memoryID, projectID, MaxLineageLinks+1)
		if err != nil {
			return err
		}
		sealed, err := collectSupersessions(rows)
		if err != nil {
			return err
		}
		if len(sealed) > MaxLineageLinks {
			sealed, out.Truncated = sealed[:MaxLineageLinks], true
		}
		if out.Links, err = s.openSupersessions(ctx, tx, sealed); err != nil {
			return err
		}
		ids := map[uuid.UUID]bool{memoryID: true}
		for _, l := range out.Links {
			ids[l.Old], ids[l.New] = true, true
		}
		list := make([]uuid.UUID, 0, len(ids))
		for id := range ids {
			list = append(list, id)
		}
		mrows, err := tx.Query(ctx, `SELECT `+columns+` FROM memories WHERE project_id = $1 AND id = ANY($2) ORDER BY created_at, id`, projectID, list)
		if err != nil {
			return err
		}
		var loaded []row
		for mrows.Next() {
			var r row
			if err := scan(mrows, &r); err != nil {
				mrows.Close()
				return err
			}
			loaded = append(loaded, r)
		}
		mrows.Close()
		if err := mrows.Err(); err != nil {
			return err
		}
		for i := range loaded {
			if err := s.open(ctx, tx, &loaded[i]); err != nil {
				return err
			}
			m := loaded[i].Memory
			out.Memories = append(out.Memories, LineageMemory{ID: m.ID, Kind: m.Kind, Status: m.Status, Title: m.Title,
				CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt})
		}
		return nil
	})
	if err != nil {
		return Lineage{}, fmt.Errorf("memories: lineage: %w", err)
	}
	return out, nil
}

// Supersessions lists every supersession in a project, oldest first: what
// an export carries.
func (s *Service) Supersessions(ctx context.Context, principalID, projectID uuid.UUID) ([]Supersession, error) {
	if err := s.checkCapability(ctx, principalID, projectID, auth.CapPlanRead); err != nil {
		return nil, err
	}
	var out []Supersession
	err := db.WithPrincipal(ctx, s.pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+supersessionColumns+supersessionFrom+` WHERE s.project_id = $1 ORDER BY s.created_at, s.id`, projectID)
		if err != nil {
			return err
		}
		sealed, err := collectSupersessions(rows)
		if err != nil {
			return err
		}
		out, err = s.openSupersessions(ctx, tx, sealed)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("memories: supersessions: %w", err)
	}
	return out, nil
}

// History returns every version of a memory, the current one first.
func (s *Service) History(ctx context.Context, principalID, projectID, memoryID uuid.UUID) ([]Version, error) {
	if err := s.checkCapability(ctx, principalID, projectID, auth.CapPlanRead); err != nil {
		return nil, err
	}
	var out []Version
	err := db.WithPrincipal(ctx, s.pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		cur, err := s.load(ctx, tx, projectID, memoryID, false)
		if err != nil {
			return err
		}
		var writtenBy *uuid.UUID
		var writtenVia string
		var writtenAt time.Time
		if err := tx.QueryRow(ctx,
			`SELECT COALESCE(m.updated_by_principal, m.created_by_principal),
			        COALESCE(c.agent_name, ''),
			        COALESCE(m.version_written_at, CASE WHEN m.version = 1 THEN m.created_at ELSE m.updated_at END)
			 FROM memories m LEFT JOIN client_credentials c
			   ON c.id = CASE WHEN m.updated_by_principal IS NULL THEN m.created_by_client ELSE m.updated_by_client END
			 WHERE m.id = $1`, memoryID).Scan(&writtenBy, &writtenVia, &writtenAt); err != nil {
			return err
		}
		out = append(out, Version{Version: cur.Version, Kind: cur.Kind, Title: cur.Title, Body: cur.Body, Branch: cur.Branch,
			TicketKey: cur.TicketKey, TicketURL: cur.TicketURL, Tags: cur.Tags, Assignee: cur.Assignee,
			WrittenBy: writtenBy, WrittenVia: writtenVia, WrittenAt: writtenAt, Current: true})

		rows, err := tx.Query(ctx,
			`SELECT v.version, v.kind, COALESCE(v.branch, ''), COALESCE(v.ticket_key, ''), COALESCE(v.ticket_url, ''), v.tags,
			        v.assignee_principal, v.ciphertext, v.nonce, v.wrapped_dek, v.project_key_version,
			        v.written_by_principal, COALESCE(c.agent_name, ''), v.written_at
			 FROM memory_versions v LEFT JOIN client_credentials c ON c.id = v.written_by_client
			 WHERE v.memory_id = $1 AND v.project_id = $2 ORDER BY v.version DESC`, memoryID, projectID)
		if err != nil {
			return err
		}
		type sealedVersion struct {
			Version
			e envelope
		}
		var list []sealedVersion
		for rows.Next() {
			var v sealedVersion
			if err := rows.Scan(&v.Version.Version, &v.Kind, &v.Branch, &v.TicketKey, &v.TicketURL, &v.Tags, &v.Assignee,
				&v.e.ciphertext, &v.e.nonce, &v.e.wrappedDEK, &v.e.keyVersion, &v.WrittenBy, &v.WrittenVia, &v.WrittenAt); err != nil {
				rows.Close()
				return err
			}
			list = append(list, v)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, v := range list {
			r := row{Memory: Memory{ID: memoryID, ProjectID: projectID, Version: v.Version.Version}, e: v.e}
			if err := s.open(ctx, tx, &r); err != nil {
				return err
			}
			v.Title, v.Body = r.Title, r.Body
			out = append(out, v.Version)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("memories: history: %w", err)
	}
	return out, nil
}

// Names resolves principals a lineage or a history mentions to names, as
// People does for a list of memories. Names only, never content.
func (s *Service) Names(ctx context.Context, principalID uuid.UUID, ids []*uuid.UUID) (map[uuid.UUID]Person, error) {
	set := map[uuid.UUID]bool{}
	for _, id := range ids {
		if id != nil {
			set[*id] = true
		}
	}
	var out map[uuid.UUID]Person
	err := db.WithPrincipal(ctx, s.pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		var err error
		out, err = resolvePeople(ctx, tx, set)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("memories: names: %w", err)
	}
	return out, nil
}
