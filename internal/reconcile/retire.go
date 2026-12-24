package reconcile

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/audit"
)

// ErrNoHealthRecord is returned for a source that never reported, or that is
// already retired.
var ErrNoHealthRecord = errors.New("no health record")

// SourceActiveError refuses to retire a source that reported too recently to
// be taken for gone.
type SourceActiveError struct {
	Source      string
	LastAttempt time.Time
	// Window is the silence required.
	Window time.Duration
}

func (e *SourceActiveError) Error() string {
	return fmt.Sprintf("source %s is still active: it last reported at %s and must be silent for more than %s",
		e.Source, e.LastAttempt.UTC().Format(time.RFC3339), e.Window)
}

// Retirement is a request to retire a source.
type Retirement struct {
	Source string
	// Window gives the silence required of a source, from the interval and
	// timeout of its last health record (zero when it declared none).
	Window func(interval, timeout time.Duration) time.Duration
	// Actor and Reason go to the audit entry.
	Actor, Reason string
}

// RetireSource removes the health record of a source that is gone for good, and
// with it its row of the health board and its metrics. It changes nothing of
// the inventory: no claim, relation or object. The removal and its audit entry
// are committed together, or not at all. A source that reports again gets a new
// record. It returns the time of the last run the record held.
func (e *Engine) RetireSource(ctx context.Context, rt Retirement) (time.Time, error) {
	var last time.Time
	log := &audit.Log{Store: e.Store, Now: e.Now}
	err := e.Store.InTx(ctx, func(tx pgx.Tx) error {
		var collector, target, version string
		var success *time.Time
		var failures, intervalMS, timeoutMS int64
		// The lock makes a run arriving now either come first, and be seen
		// here, or wait and write a new record.
		err := tx.QueryRow(ctx, `SELECT collector, target, version, last_attempt, last_success, failures, interval_ms, timeout_ms
			FROM source_health WHERE source = $1 FOR UPDATE`, rt.Source).
			Scan(&collector, &target, &version, &last, &success, &failures, &intervalMS, &timeoutMS)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoHealthRecord
		}
		if err != nil {
			return err
		}
		window := rt.Window(time.Duration(intervalMS)*time.Millisecond, time.Duration(timeoutMS)*time.Millisecond)
		if e.now().Sub(last) <= window {
			return &SourceActiveError{Source: rt.Source, LastAttempt: last, Window: window}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM source_health WHERE source = $1`, rt.Source); err != nil {
			return err
		}
		details := map[string]any{
			"collector": collector, "target": target, "version": version, "failures": failures,
			"last_attempt": last.UTC(), "last_success": success,
		}
		if rt.Reason != "" {
			details["reason"] = rt.Reason
		}
		_, err = log.AppendTx(ctx, tx, audit.Entry{Actor: rt.Actor, Action: "source.retire", Target: rt.Source, Details: details})
		return err
	})
	if err != nil {
		return time.Time{}, err
	}
	return last, nil
}
