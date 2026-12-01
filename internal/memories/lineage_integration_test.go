package memories_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/memories"
	"github.com/koduj-dev/context-commander/internal/projects"
)

// Every edit keeps the version it replaces, as stored, with who wrote it;
// a refused edit keeps nothing (docs/adr/0045).
func TestEditsKeepEveryVersion(t *testing.T) {
	f := newFixture(t)
	alice := f.join(f.projectID, "Alice", projects.RoleContributor)
	bob := f.join(f.projectID, "Bob", projects.RoleContributor)
	// bob works through a personal agent (docs/adr/0044).
	if err := db.WithoutPrincipal(f.ctx, f.ownerPool, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE client_credentials SET agent_name = 'claude-laptop' WHERE id = $1`, bob.clientID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	m := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindGotcha, Title: "FairPlay wants the skd URI", Body: "only the asset id", Branch: "main"})

	title, body := "FairPlay wants the whole skd:// URI", "not just the asset id"
	v2, err := f.svc.Update(f.ctx, bob.principalID, &bob.clientID, f.projectID, m.ID, memories.Update{ExpectedVersion: 1, Title: &title, Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	// A stale edit is refused and leaves no version behind.
	stale := "lost"
	if _, err := f.svc.Update(f.ctx, alice.principalID, &alice.clientID, f.projectID, m.ID, memories.Update{ExpectedVersion: 1, Title: &stale}); !errors.Is(err, memories.ErrConflict) {
		t.Fatalf("a stale edit: %v", err)
	}
	branch := "target_sdk_update"
	if _, err := f.svc.Update(f.ctx, alice.principalID, &alice.clientID, f.projectID, m.ID, memories.Update{ExpectedVersion: v2.Version, Branch: &branch}); err != nil {
		t.Fatal(err)
	}

	hist, err := f.svc.History(f.ctx, alice.principalID, f.projectID, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 3 {
		t.Fatalf("%d versions, want 3: %+v", len(hist), hist)
	}
	cur, v2h, v1 := hist[0], hist[1], hist[2]
	if !cur.Current || cur.Version != 3 || cur.Branch != "target_sdk_update" || cur.Title != title || *cur.WrittenBy != alice.principalID || cur.WrittenVia != "" {
		t.Errorf("current: %+v", cur)
	}
	if v2h.Current || v2h.Version != 2 || v2h.Title != title || v2h.Body != body || v2h.Branch != "main" ||
		*v2h.WrittenBy != bob.principalID || v2h.WrittenVia != "claude-laptop" {
		t.Errorf("version 2: %+v", v2h)
	}
	if v1.Version != 1 || v1.Title != "FairPlay wants the skd URI" || v1.Body != "only the asset id" || *v1.WrittenBy != alice.principalID ||
		v1.Kind != memories.KindGotcha {
		t.Errorf("version 1: %+v", v1)
	}
	if !v1.WrittenAt.Before(v2h.WrittenAt) || v2h.WrittenAt.After(cur.WrittenAt) {
		t.Errorf("versions out of order: %v %v %v", v1.WrittenAt, v2h.WrittenAt, cur.WrittenAt)
	}
	// A status change writes no text and so no version.
	if _, err := f.svc.SetStatus(f.ctx, alice.principalID, &alice.clientID, f.projectID, m.ID, memories.StatusArchived); err != nil {
		t.Fatal(err)
	}
	if hist, _ := f.svc.History(f.ctx, alice.principalID, f.projectID, m.ID); len(hist) != 3 || !hist[0].WrittenAt.Equal(cur.WrittenAt) {
		t.Errorf("archiving changed the history: %+v", hist)
	}
	// A reader reads it; nobody can rewrite or remove a version.
	rita := f.join(f.projectID, "Rita", projects.RoleReader)
	if _, err := f.svc.History(f.ctx, rita.principalID, f.projectID, m.ID); err != nil {
		t.Errorf("a reader reading history: %v", err)
	}
	f.refused(alice, `UPDATE memory_versions SET kind = 'note'`)
	f.refused(alice, `DELETE FROM memory_versions`)
}

// Nobody deletes a memory: the database itself refuses cc_app.
func TestMemoriesCannotBeDeleted(t *testing.T) {
	f := newFixture(t)
	alice := f.join(f.projectID, "Alice", projects.RoleOwner)
	f.create(alice, f.projectID, memories.NewMemory{Title: "kept"})
	f.refused(alice, `DELETE FROM memories`)
	f.refused(alice, `DELETE FROM memory_supersessions`)
}

// refused runs sql as m through cc_app and wants a permission error.
func (f *fixture) refused(m member, sql string) {
	f.t.Helper()
	err := db.WithPrincipal(f.ctx, f.appPool, db.Principal{ID: m.principalID}, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, sql)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		f.t.Errorf("%s through cc_app: %v, want permission denied", sql, err)
	}
}

// Facts are replaced at once, with a reason, many to many; the rules that
// keep a lineage a lineage hold.
func TestSupersedingFacts(t *testing.T) {
	f := newFixture(t)
	alice := f.join(f.projectID, "Alice", projects.RoleContributor)
	a := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindFinding, Title: "Widevine is on master"})
	b := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindFinding, Title: "Widevine is on target_sdk_update"})
	c := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindFinding, Title: "Lab ČT 2 has only FairPlay"})
	d := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindNote, Title: "Lab sources, summarised"})
	sup := func(old, new memories.Memory, reason string) (memories.Supersession, error) {
		return f.svc.Supersede(f.ctx, alice.principalID, &alice.clientID, f.projectID, old.ID, new.ID, reason)
	}

	if _, err := sup(a, b, "  "); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("no reason: %v", err)
	}
	if _, err := sup(a, b, strings.Repeat("x", memories.MaxReason+1)); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("a reason too long: %v", err)
	}
	if _, err := sup(a, a, "x"); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("itself: %v", err)
	}
	if _, err := f.svc.Supersede(f.ctx, alice.principalID, &alice.clientID, f.projectID, a.ID, uuid.New(), "x"); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("an unknown replacement: %v", err)
	}

	sp, err := sup(a, b, "the branch moved before the Android TV release")
	if err != nil || sp.Status != memories.SupersessionAccepted || sp.DecidedAt == nil {
		t.Fatalf("a fact replaced by a token: %+v, %v", sp, err)
	}
	got, _ := f.svc.Get(f.ctx, alice.principalID, f.projectID, a.ID)
	if got.Status != memories.StatusSuperseded || got.SupersededBy == nil || *got.SupersededBy != b.ID {
		t.Errorf("after: %+v", got)
	}
	if _, err := sup(a, b, "again"); !errors.Is(err, memories.ErrAlreadyLinked) {
		t.Errorf("the same pair twice: %v", err)
	}
	// Many to many: one note replaces two findings, and a superseded memory
	// can gain a second replacement.
	if _, err := sup(b, d, "summarised in one note"); err != nil {
		t.Fatal(err)
	}
	if _, err := sup(c, d, "summarised in one note"); err != nil {
		t.Fatal(err)
	}
	if _, err := sup(a, d, "also covered there"); err != nil {
		t.Errorf("a second replacement of a superseded memory: %v", err)
	}
	// The replacement must be in force.
	if _, err := sup(d, b, "back"); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("replaced by a superseded memory: %v", err)
	}
	// No loops, however long the chain: e replaces d, then d may not
	// replace e (direct) and a fresh memory cannot be slotted in to close it.
	e := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindNote, Title: "e"})
	if _, err := sup(d, e, "newer"); err != nil {
		t.Fatal(err)
	}
	g := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindNote, Title: "g"})
	if _, err := sup(e, g, "newer still"); err != nil {
		t.Fatal(err)
	}
	if cyc, err := f.svc.Supersede(f.ctx, alice.principalID, &alice.clientID, f.projectID, g.ID, e.ID, "loop"); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("e superseded is not active, so this is refused either way: %+v %v", cyc, err)
	}
	// An archived memory is not in force: nothing to replace.
	h := f.create(alice, f.projectID, memories.NewMemory{Title: "h"})
	if _, err := f.svc.SetStatus(f.ctx, alice.principalID, &alice.clientID, f.projectID, h.ID, memories.StatusArchived); err != nil {
		t.Fatal(err)
	}
	if _, err := sup(h, g, "x"); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("replacing an archived memory: %v", err)
	}
	// A superseded memory is never set active or archived again.
	for _, status := range []string{memories.StatusActive, memories.StatusArchived} {
		if _, err := f.svc.SetStatus(f.ctx, alice.principalID, &alice.clientID, f.projectID, a.ID, status); !errors.Is(err, memories.ErrInvalid) {
			t.Errorf("a superseded memory set %s: %v", status, err)
		}
	}
	// An archived one comes back.
	if back, err := f.svc.SetStatus(f.ctx, alice.principalID, &alice.clientID, f.projectID, h.ID, memories.StatusActive); err != nil || back.Status != memories.StatusActive {
		t.Errorf("an archived memory brought back: %+v, %v", back, err)
	}
}

// A loop is refused even through a pending proposal, which is the only
// way two in-force memories can point at each other.
func TestNoLoopsThroughProposals(t *testing.T) {
	f := newFixture(t)
	alice := f.join(f.projectID, "Alice", projects.RoleContributor)
	x := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindDecision, Title: "x"})
	y := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindDecision, Title: "y"})
	if sp, err := f.svc.Supersede(f.ctx, alice.principalID, &alice.clientID, f.projectID, x.ID, y.ID, "y is better"); err != nil || sp.Status != memories.SupersessionProposed {
		t.Fatalf("proposal: %+v, %v", sp, err)
	}
	if _, err := f.svc.Supersede(f.ctx, alice.principalID, f.session(alice), f.projectID, y.ID, x.ID, "x is better"); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("the reverse of a pending proposal: %v", err)
	}
}

// Decisions: only a decision replaces a decision; a token only proposes; a
// person in the interface accepts or rejects, and nothing about the
// proposal is lost either way.
func TestSupersedingDecisions(t *testing.T) {
	f := newFixture(t)
	alice := f.join(f.projectID, "Alice", projects.RoleContributor)
	bob := f.join(f.projectID, "Bob", projects.RoleContributor)
	rita := f.join(f.projectID, "Rita", projects.RoleReader)
	mysql := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindDecision, Title: "Use MySQL"})
	pg := f.create(bob, f.projectID, memories.NewMemory{Kind: memories.KindDecision, Title: "Use Postgres"})
	note := f.create(bob, f.projectID, memories.NewMemory{Kind: memories.KindNote, Title: "Postgres is nicer"})

	if _, err := f.svc.Supersede(f.ctx, bob.principalID, &bob.clientID, f.projectID, mysql.ID, note.ID, "x"); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("a decision replaced by a note: %v", err)
	}
	sp, err := f.svc.Supersede(f.ctx, bob.principalID, &bob.clientID, f.projectID, mysql.ID, pg.ID, "we need JSON operators")
	if err != nil || sp.Status != memories.SupersessionProposed || sp.DecidedAt != nil {
		t.Fatalf("an agent replacing a decision: %+v, %v", sp, err)
	}
	if got, _ := f.svc.Get(f.ctx, alice.principalID, f.projectID, mysql.ID); got.Status != memories.StatusActive || got.SupersededBy != nil {
		t.Errorf("a proposal took effect: %+v", got)
	}
	if _, err := f.svc.Supersede(f.ctx, bob.principalID, &bob.clientID, f.projectID, mysql.ID, pg.ID, "again"); !errors.Is(err, memories.ErrAlreadyLinked) {
		t.Errorf("proposing the same pair twice: %v", err)
	}

	// Deciding takes a person in the interface with write access.
	if _, err := f.svc.Decide(f.ctx, alice.principalID, &alice.clientID, f.projectID, sp.ID, true, ""); !errors.Is(err, memories.ErrNeedsPerson) {
		t.Errorf("accepting with a token: %v", err)
	}
	if _, err := f.svc.Decide(f.ctx, rita.principalID, f.session(rita), f.projectID, sp.ID, true, ""); !errors.Is(err, memories.ErrForbidden) {
		t.Errorf("a reader accepting: %v", err)
	}
	if _, err := f.svc.Decide(f.ctx, alice.principalID, f.session(alice), f.projectID, uuid.New(), true, ""); !errors.Is(err, memories.ErrNotFound) {
		t.Errorf("an unknown proposal: %v", err)
	}
	aliceSession := f.session(alice)
	acc, err := f.svc.Decide(f.ctx, alice.principalID, aliceSession, f.projectID, sp.ID, true, "agreed in standup")
	if err != nil || acc.Status != memories.SupersessionAccepted || acc.DecidedAt == nil || *acc.DecidedBy != alice.principalID {
		t.Fatalf("accepting: %+v, %v", acc, err)
	}
	if got, _ := f.svc.Get(f.ctx, alice.principalID, f.projectID, mysql.ID); got.Status != memories.StatusSuperseded || *got.SupersededBy != pg.ID {
		t.Errorf("accepted, but: %+v", got)
	}
	if _, err := f.svc.Decide(f.ctx, alice.principalID, aliceSession, f.projectID, sp.ID, false, ""); !errors.Is(err, memories.ErrNotProposed) {
		t.Errorf("deciding twice: %v", err)
	}

	// A rejected proposal stays, with its note, and the pair may be
	// proposed again.
	sqlite := f.create(bob, f.projectID, memories.NewMemory{Kind: memories.KindDecision, Title: "Use SQLite"})
	p2, err := f.svc.Supersede(f.ctx, bob.principalID, &bob.clientID, f.projectID, pg.ID, sqlite.ID, "fewer moving parts")
	if err != nil {
		t.Fatal(err)
	}
	rej, err := f.svc.Decide(f.ctx, alice.principalID, aliceSession, f.projectID, p2.ID, false, "we need concurrent writers")
	if err != nil || rej.Status != memories.SupersessionRejected {
		t.Fatalf("rejecting: %+v, %v", rej, err)
	}
	if got, _ := f.svc.Get(f.ctx, alice.principalID, f.projectID, pg.ID); got.Status != memories.StatusActive {
		t.Errorf("a rejected proposal took effect: %+v", got)
	}
	if _, err := f.svc.Supersede(f.ctx, bob.principalID, &bob.clientID, f.projectID, pg.ID, sqlite.ID, "with WAL it copes"); err != nil {
		t.Errorf("proposing a rejected pair again: %v", err)
	}

	// A person replaces a decision directly.
	direct, err := f.svc.Supersede(f.ctx, alice.principalID, aliceSession, f.projectID, sqlite.ID, pg.ID, "x")
	if !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("closing a loop through a proposal: %+v, %v", direct, err)
	}

	// Accepting checks the world as it is now: a replacement archived since
	// the proposal cannot take effect.
	cockroach := f.create(bob, f.projectID, memories.NewMemory{Kind: memories.KindDecision, Title: "Use CockroachDB"})
	p3, err := f.svc.Supersede(f.ctx, bob.principalID, &bob.clientID, f.projectID, pg.ID, cockroach.ID, "scale out")
	if err != nil {
		t.Fatal(err)
	}
	// Archiving a decision takes it out of force, so a token may not.
	if _, err := f.svc.SetStatus(f.ctx, bob.principalID, &bob.clientID, f.projectID, cockroach.ID, memories.StatusArchived); !errors.Is(err, memories.ErrNeedsPerson) {
		t.Errorf("a token archiving a decision: %v", err)
	}
	if _, err := f.svc.SetStatus(f.ctx, bob.principalID, f.session(bob), f.projectID, cockroach.ID, memories.StatusArchived); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetStatus(f.ctx, bob.principalID, &bob.clientID, f.projectID, cockroach.ID, memories.StatusActive); !errors.Is(err, memories.ErrNeedsPerson) {
		t.Errorf("a token bringing a decision back into force: %v", err)
	}
	if _, err := f.svc.Decide(f.ctx, alice.principalID, aliceSession, f.projectID, p3.ID, true, ""); !errors.Is(err, memories.ErrInvalid) {
		t.Errorf("accepting an archived replacement: %v", err)
	}

	// The lineage tells the whole story from any point in it.
	lin, err := f.svc.Lineage(f.ctx, rita.principalID, f.projectID, pg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if lin.Truncated || len(lin.Memories) != 4 || len(lin.Links) != 4 {
		t.Fatalf("lineage: %d memories, %d links: %+v", len(lin.Memories), len(lin.Links), lin)
	}
	byReason := map[string]memories.Supersession{}
	for _, l := range lin.Links {
		byReason[l.Reason] = l
	}
	if l := byReason["we need JSON operators"]; l.Status != memories.SupersessionAccepted || l.Old != mysql.ID || l.New != pg.ID ||
		*l.CreatedBy != bob.principalID || l.Note != "agreed in standup" {
		t.Errorf("accepted link: %+v", l)
	}
	if l := byReason["fewer moving parts"]; l.Status != memories.SupersessionRejected || l.Note != "we need concurrent writers" {
		t.Errorf("rejected link: %+v", l)
	}
	if l := byReason["with WAL it copes"]; l.Status != memories.SupersessionProposed {
		t.Errorf("pending link: %+v", l)
	}
	// A memory outside any chain is its own lineage.
	if lone, err := f.svc.Lineage(f.ctx, alice.principalID, f.projectID, note.ID); err != nil || len(lone.Memories) != 1 || len(lone.Links) != 0 {
		t.Errorf("a lone memory: %+v, %v", lone, err)
	}
}

// An edit cannot change a decision behind the hierarchy's back: a token may
// relabel it, but rewriting its words or its kind takes a person.
func TestAgentsCannotRewriteDecisions(t *testing.T) {
	f := newFixture(t)
	alice := f.join(f.projectID, "Alice", projects.RoleContributor)
	d := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindDecision, Title: "Use MySQL", Body: "familiar"})
	title, body, kind, branch := "Use Postgres", "better", memories.KindNote, "db-switch"
	for name, u := range map[string]memories.Update{
		"title": {ExpectedVersion: 1, Title: &title},
		"body":  {ExpectedVersion: 1, Body: &body},
		"kind":  {ExpectedVersion: 1, Kind: &kind},
	} {
		if _, err := f.svc.Update(f.ctx, alice.principalID, &alice.clientID, f.projectID, d.ID, u); !errors.Is(err, memories.ErrNeedsPerson) {
			t.Errorf("a token rewriting a decision's %s: %v", name, err)
		}
	}
	same := "Use MySQL"
	relabelled, err := f.svc.Update(f.ctx, alice.principalID, &alice.clientID, f.projectID, d.ID, memories.Update{ExpectedVersion: 1, Branch: &branch, Title: &same})
	if err != nil || relabelled.Branch != "db-switch" {
		t.Fatalf("a token relabelling a decision: %+v, %v", relabelled, err)
	}
	if _, err := f.svc.Update(f.ctx, alice.principalID, f.session(alice), f.projectID, d.ID, memories.Update{ExpectedVersion: 2, Title: &title}); err != nil {
		t.Errorf("a person rewriting a decision: %v", err)
	}
	// Facts are anyone's to correct.
	n := f.create(alice, f.projectID, memories.NewMemory{Kind: memories.KindFinding, Title: "x"})
	if _, err := f.svc.Update(f.ctx, alice.principalID, &alice.clientID, f.projectID, n.ID, memories.Update{ExpectedVersion: 1, Title: &title}); err != nil {
		t.Errorf("a token correcting a finding: %v", err)
	}
}
