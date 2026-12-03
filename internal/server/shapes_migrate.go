package server

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// Before the server hashed a canonical outline (issue #132), it hashed the bytes it was sent, and
// each page load re-sent every line of a machine's shapes.jsonl and counted it again. So one
// outline sits under many IDs, and seen counts re-reports. collapseShapes rewrites the table
// once: one row per account and canonical outline, under the canonical ID, keeping the earliest
// first_seen and the latest last_seen. seen is not summed: re-reports are not sightings, so each
// collapsed row counts as one recording, the old-style line (no recordedAt) it came from, which
// is also marked as counted so that re-sending it changes nothing.

const collapseShapesMigration = "2026-12-shapes-canonical"

// storedShape is a row of the shapes table as it stood.
type storedShape struct {
	Owner, ID, Where string
	Shape            json.RawMessage
	AgentVersion     string
	FirstSeen        time.Time
	LastSeen         time.Time
}

// collapsedShape is a row as it will be.
type collapsedShape struct {
	Owner string
	Row   ReportedShape
}

// collapse groups rows by account and canonical outline. A row whose outline does not parse is
// left out (it is dropped). The agent version is the earliest row's: rows were tagged with the
// reporting machine's version, and the earliest report is the nearest to when it was recorded.
func collapse(rows []storedShape) []collapsedShape {
	byKey := map[[2]string]*collapsedShape{}
	var order [][2]string
	for _, r := range rows {
		shape, ok := canonicalShape(r.Shape)
		if !ok {
			continue
		}
		key := [2]string{r.Owner, shapeID(r.Where, shape)}
		c := byKey[key]
		if c == nil {
			c = &collapsedShape{Owner: r.Owner, Row: ReportedShape{ID: key[1], Where: r.Where, Shape: shape, AgentVersion: r.AgentVersion, Count: 1, FirstSeen: r.FirstSeen, LastSeen: r.LastSeen}}
			byKey[key] = c
			order = append(order, key)
		} else {
			if r.FirstSeen.Before(c.Row.FirstSeen) {
				c.Row.FirstSeen, c.Row.AgentVersion = r.FirstSeen, r.AgentVersion
			}
			if r.LastSeen.After(c.Row.LastSeen) {
				c.Row.LastSeen = r.LastSeen
			}
		}
	}
	sort.Slice(order, func(i, j int) bool {
		return order[i][0] < order[j][0] || order[i][0] == order[j][0] && order[i][1] < order[j][1]
	})
	out := make([]collapsedShape, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	return out
}

// collapseShapes runs the collapse once per database. Replicas starting together wait on the
// table lock; the one that goes second finds the migration recorded and does nothing.
func (p *PostgresStore) collapseShapes(ctx context.Context) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE shapes IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO migrations (name) VALUES ($1) ON CONFLICT DO NOTHING`, collapseShapesMigration)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT owner, id, place, shape, agent_version, first_seen, last_seen FROM shapes`)
		if err != nil {
			return err
		}
		stored, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (storedShape, error) {
			var s storedShape
			var shape []byte
			err := row.Scan(&s.Owner, &s.ID, &s.Where, &shape, &s.AgentVersion, &s.FirstSeen, &s.LastSeen)
			s.Shape = shape
			return s, err
		})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM shapes`); err != nil {
			return err
		}
		for _, c := range collapse(stored) {
			r := c.Row
			if _, err := tx.Exec(ctx, `
				INSERT INTO shapes (owner, id, place, shape, agent_version, seen, first_seen, last_seen) VALUES ($1, $2, $3, $4, $5, 1, $6, $7)`,
				c.Owner, r.ID, r.Where, []byte(r.Shape), r.AgentVersion, r.FirstSeen, r.LastSeen); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO shape_sightings (owner, id, recorded) VALUES ($1, $2, '')`, c.Owner, r.ID); err != nil {
				return err
			}
		}
		return nil
	})
}
