package reconcile

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// SweepAbsent marks as absent every observed object no source confirmed for
// longer than the policy's AbsentAfter, provided its sources have run since:
// a collection that stopped says nothing about what it used to see (ADR 0007).
//
// A source holds an object it claims (other than by declaration) while its
// health record shows no success later than last_seen plus the heartbeat
// (ConfirmEvery): every pass that sees the object leaves last_seen within that
// distance of last_success. Every such source must have looked and missed it.
// A source with no health record holds nothing, and a source silent for longer
// than SourceSilentAfter (its last success, or the object's last_seen if it
// never succeeded) stops holding.
//
// Objects are never deleted: absence is a historised state, so "when did this
// disk disappear" stays answerable. Declared-only objects are never marked
// absent; nothing is expected to see them.
func (e *Engine) SweepAbsent(ctx context.Context) ([]string, error) {
	now := e.now()
	cutoff := now.Add(-e.Policy.absentAfter())
	var ids []string
	err := e.Store.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7426201)`); err != nil {
			return err
		}
		var cs int64
		if err := tx.QueryRow(ctx, `INSERT INTO changesets (at, source, reason, kind) VALUES ($1, 'system:absence', 'not observed since cutoff', 'system') RETURNING id`, now).Scan(&cs); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE objects o SET status = 'absent'
			WHERE o.observed AND o.status = 'active' AND o.last_seen < $1
			AND NOT EXISTS (
				SELECT 1 FROM claims c JOIN source_health h ON h.source = c.source
				WHERE c.object_id = o.id AND c.confidence <> 'declared'
				AND coalesce(h.last_success, o.last_seen) >= $2
				AND (h.last_success IS NULL OR h.last_success <= o.last_seen + $3::interval))
			RETURNING o.id::text, o.type`, cutoff, now.Add(-e.Policy.sourceSilentAfter()), e.Policy.confirmEvery())
		if err != nil {
			return err
		}
		types := map[string]string{}
		for rows.Next() {
			var id, t string
			if err := rows.Scan(&id, &t); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
			types[id] = t
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(ids) == 0 {
			_, err := tx.Exec(ctx, `DELETE FROM changesets WHERE id = $1`, cs)
			return err
		}
		r := &run{e: e, tx: tx, now: now, cs: cs, res: &Result{}, types: types, touched: map[string]bool{}}
		r.b = nil
		raw, _ := json.Marshal("absent")
		for _, id := range ids {
			if err := r.writeHistory(ctx, id, "_status", &candidate{Source: "system:absence", Value: raw, Confidence: "observed"}); err != nil {
				return err
			}
		}
		stats, _ := json.Marshal(map[string]int{"absent": len(ids)})
		if _, err := tx.Exec(ctx, `UPDATE changesets SET stats = $2 WHERE id = $1`, cs, stats); err != nil {
			return err
		}
		return notify(ctx, tx, cs)
	})
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 && e.OnCommit != nil {
		e.OnCommit(Result{Touched: ids})
	}
	return ids, nil
}
