package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/JohnnyMatteus/garden-iot/services/api/domain"
)

// Proposals implementa application.ProposalStore sobre garden.irrigation_proposal (RLS por tenant).
type Proposals struct{ DB *DB }

const proposalCols = `id, garden_id, bed_id, node_id, duration_seconds, rationale, sources, confidence, status, violations,
	requested_by, created_at, COALESCE(decided_by, ''), decided_at, COALESCE(command_id::text, '')`

func scanProposal(r pgx.Row) (p domain.Proposal, err error) {
	var sources, violations []byte
	if err = r.Scan(&p.ID, &p.GardenID, &p.BedID, &p.NodeID, &p.DurationSeconds, &p.Rationale, &sources, &p.Confidence, &p.Status,
		&violations, &p.RequestedBy, &p.CreatedAt, &p.DecidedBy, &p.DecidedAt, &p.CommandID); err != nil {
		return
	}
	if err = json.Unmarshal(sources, &p.Sources); err != nil {
		return
	}
	err = json.Unmarshal(violations, &p.Violations)
	return
}

func (s Proposals) Create(ctx context.Context, tenant string, p domain.Proposal) error {
	sources, err := json.Marshal(p.Sources)
	if err != nil {
		return err
	}
	violations, err := json.Marshal(p.Violations)
	if err != nil {
		return err
	}
	return mapErr(s.DB.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO garden.irrigation_proposal
			(id, tenant_id, garden_id, bed_id, node_id, duration_seconds, rationale, sources, confidence, status, violations, requested_by, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			p.ID, tenant, p.GardenID, p.BedID, p.NodeID, p.DurationSeconds, p.Rationale, sources, string(p.Confidence), string(p.Status),
			violations, p.RequestedBy, p.CreatedAt)
		return e
	}))
}

func (s Proposals) Get(ctx context.Context, tenant, gardenID, id string) (p domain.Proposal, err error) {
	err = s.DB.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		var e error
		p, e = scanProposal(tx.QueryRow(ctx, `SELECT `+proposalCols+` FROM garden.irrigation_proposal WHERE garden_id = $1 AND id = $2`, gardenID, id))
		return e
	})
	return p, mapErr(err)
}

func (s Proposals) List(ctx context.Context, tenant, gardenID string, status domain.ProposalStatus, limit int) (out []domain.Proposal, err error) {
	err = s.DB.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		rows, qerr := tx.Query(ctx, `SELECT `+proposalCols+` FROM garden.irrigation_proposal
			WHERE garden_id = $1 AND ($2 = '' OR status = $2) ORDER BY created_at DESC LIMIT $3`, gardenID, string(status), limit)
		if qerr != nil {
			return qerr
		}
		out, qerr = collect(rows, func(r pgx.Rows) (domain.Proposal, error) { return scanProposal(r) })
		return qerr
	})
	return out, mapErr(err)
}

func (s Proposals) Transition(ctx context.Context, tenant, id string, from, to domain.ProposalStatus, by string, at time.Time) error {
	return mapErr(s.DB.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		tag, e := tx.Exec(ctx, `UPDATE garden.irrigation_proposal SET status = $3, decided_by = NULLIF($4, ''),
			decided_at = CASE WHEN $4 = '' THEN NULL ELSE $5::timestamptz END WHERE id = $1 AND status = $2`,
			id, string(from), string(to), by, at)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrConflict
		}
		return nil
	}))
}

func (s Proposals) AttachCommand(ctx context.Context, tenant, id, commandID string) error {
	return mapErr(s.DB.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `UPDATE garden.irrigation_proposal SET command_id = $2 WHERE id = $1`, id, commandID)
		return e
	}))
}
