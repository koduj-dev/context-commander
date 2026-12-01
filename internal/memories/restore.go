package memories

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/auth"
	"github.com/koduj-dev/context-commander/internal/db"
)

// What a project import uses to bring back a memory's past and its lineage
// (internal/portability, docs/adr/0045). Content is encrypted under the new
// project's key exactly as a normal write would be; only the record of who
// and when comes from the archive.

// VersionSnapshot is one earlier version as an archive carries it.
type VersionSnapshot struct {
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
	WrittenAt time.Time
}

// RestoreHistory gives an imported memory its earlier versions and moves it
// to the version number it had, re-sealing its current text under that
// number. currentVersion below 2 with no versions leaves it as created.
func (s *Service) RestoreHistory(ctx context.Context, principalID, projectID, memoryID uuid.UUID, currentVersion int, older []VersionSnapshot) error {
	if err := s.checkCapability(ctx, principalID, projectID, auth.CapPlanWrite); err != nil {
		return err
	}
	if currentVersion < 1 {
		currentVersion = 1
	}
	for _, v := range older {
		if v.Version < 1 || v.Version >= currentVersion {
			return invalid("version %d of memory %s is not below its current version %d", v.Version, memoryID, currentVersion)
		}
	}
	err := db.WithPrincipal(ctx, s.pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		m, err := s.load(ctx, tx, projectID, memoryID, true)
		if err != nil {
			return err
		}
		for _, v := range older {
			snap := Memory{ID: memoryID, ProjectID: projectID, Version: v.Version, Kind: v.Kind, Title: v.Title, Body: v.Body,
				Branch: v.Branch, TicketKey: v.TicketKey, TicketURL: v.TicketURL, Tags: v.Tags}
			if err := normalize(&snap); err != nil {
				return fmt.Errorf("version %d: %w", v.Version, err)
			}
			e, err := s.seal(ctx, tx, snap)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO memory_versions (project_id, memory_id, version, kind, branch, ticket_key, ticket_url, tags,
				   assignee_principal, ciphertext, nonce, wrapped_dek, project_key_version, written_by_principal, written_at)
				 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
				projectID, memoryID, v.Version, snap.Kind, nullable(snap.Branch), nullable(snap.TicketKey), nullable(snap.TicketURL), snap.Tags,
				v.Assignee, e.ciphertext, e.nonce, e.wrappedDEK, e.keyVersion, v.WrittenBy, v.WrittenAt); err != nil {
				return fmt.Errorf("version %d: %w", v.Version, err)
			}
		}
		if currentVersion == m.Version {
			return nil
		}
		m.Version = currentVersion
		e, err := s.seal(ctx, tx, m)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`UPDATE memories SET version = $2, ciphertext = $3, nonce = $4, wrapped_dek = $5, project_key_version = $6 WHERE id = $1`,
			memoryID, m.Version, e.ciphertext, e.nonce, e.wrappedDEK, e.keyVersion)
		return err
	})
	if err != nil {
		return fmt.Errorf("memories: restore history: %w", err)
	}
	return nil
}

// RestoreSupersession records a supersession carried by an archive, as it
// stood: its status, its reason and note, who made and decided it, when.
// The memories' own status is restored by the import, not here.
func (s *Service) RestoreSupersession(ctx context.Context, principalID, projectID uuid.UUID, sp Supersession) error {
	if err := s.checkCapability(ctx, principalID, projectID, auth.CapPlanWrite); err != nil {
		return err
	}
	if sp.Old == sp.New {
		return invalid("a memory cannot supersede itself")
	}
	switch sp.Status {
	case SupersessionProposed:
		sp.DecidedAt, sp.DecidedBy = nil, nil
	case SupersessionAccepted, SupersessionRejected:
		if sp.DecidedAt == nil {
			at := sp.CreatedAt
			sp.DecidedAt = &at
		}
	default:
		return invalid("supersession status %q is not proposed, accepted or rejected", sp.Status)
	}
	if _, err := checkReason("reason", sp.Reason); err != nil {
		return err
	}
	if _, err := checkReason("note", sp.Note); err != nil {
		return err
	}
	if sp.ID == uuid.Nil {
		sp.ID = uuid.New()
	}
	err := db.WithPrincipal(ctx, s.pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM memories WHERE project_id = $1 AND id IN ($2, $3)`, projectID, sp.Old, sp.New).Scan(&n); err != nil {
			return err
		}
		if n != 2 {
			return invalid("both memories of a supersession must be in this project")
		}
		var ct, nonce, dek []byte
		var kv *int
		if sp.Reason != "" {
			c, no, d, k, err := s.crypto.Encrypt(ctx, tx, supersessionContext(projectID, sp.ID, "memory_supersession"), []byte(sp.Reason))
			if err != nil {
				return err
			}
			ct, nonce, dek, kv = c, no, d, &k
		}
		var nct, nnonce, ndek []byte
		var nkv *int
		if sp.Note != "" {
			c, no, d, k, err := s.crypto.Encrypt(ctx, tx, supersessionContext(projectID, sp.ID, "memory_supersession_note"), []byte(sp.Note))
			if err != nil {
				return err
			}
			nct, nnonce, ndek, nkv = c, no, d, &k
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO memory_supersessions (id, project_id, old_memory, new_memory, status, ciphertext, nonce, wrapped_dek,
			   project_key_version, created_by_principal, created_at, decided_by_principal, decided_at,
			   note_ciphertext, note_nonce, note_wrapped_dek, note_key_version)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
			sp.ID, projectID, sp.Old, sp.New, sp.Status, ct, nonce, dek, kv, sp.CreatedBy, sp.CreatedAt, sp.DecidedBy, sp.DecidedAt,
			nct, nnonce, ndek, nkv)
		return err
	})
	if err != nil {
		return fmt.Errorf("memories: restore supersession: %w", err)
	}
	return nil
}
