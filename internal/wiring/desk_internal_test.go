package wiring

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/testdb"
)

// A database that fails at start does not leave the desk without definitions until the
// next restart.
func TestDeskTriesAgainAfterADatabaseFailure(t *testing.T) {
	st := testdb.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exec := func(q string) {
		t.Helper()
		if _, err := st.Pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE desk_definitions RENAME TO away`)
	saved := deskRetry
	deskRetry = 20 * time.Millisecond
	t.Cleanup(func() { deskRetry = saved })

	w := New(&server.Config{Desk: &desk.Config{DefinitionsDir: "../../docs/examples/desk"}}, "test")
	d := server.Deps{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: prometheus.NewRegistry()}
	done := make(chan error, 1)
	go func() { done <- w.runDesk(ctx, d) }()
	select {
	case err := <-done:
		t.Fatalf("gave up: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	exec(`ALTER TABLE away RENAME TO desk_definitions`)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("never loaded")
	}
	if got, err := (&desk.Store{DB: st}).Active(context.Background()); ctx.Err() != nil || err != nil || got.Revision != 1 {
		t.Fatal(got, err)
	}
}
