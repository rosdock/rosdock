package agents

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Ended jobs of the DNS check go after a day, also when the others are kept for good (D-171);
// a job still running stays.
func TestCleanLookupJobs(t *testing.T) {
	clk := &clock{now: t0}
	r, db := testRegistry(t, clk)
	ctx := context.Background()
	add := func(id, kind string, finished time.Time) {
		t.Helper()
		var f any
		if !finished.IsZero() {
			f = store.Time(finished)
		}
		if err := db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO jobs (id, class, kind, agent, actor, status, created, finished, expires)
				VALUES (?, 'direct', ?, 'nas.example.org', 'rosdock', 'succeeded', ?, ?, ?)`, id, kind, store.Time(t0), f, store.Time(t0.Add(time.Hour)))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("old-lookup", protocol.KindDNSLookup, t0)
	add("new-lookup", protocol.KindDNSLookup, t0.Add(47*time.Hour))
	add("running-lookup", protocol.KindDNSLookup, time.Time{})
	add("old-reveal", protocol.KindReveal, t0)
	clk.set(t0.Add(48 * time.Hour))
	r.cleanJobs(ctx)
	if ids, want := jobIDs(t, db), []string{"new-lookup", "old-reveal", "running-lookup"}; !slices.Equal(ids, want) {
		t.Errorf("jobs left: %v, want %v", ids, want)
	}
	// With days to keep, the other jobs go after them, in the same write.
	r.o.JobRetentionDays = 1
	r.cleanJobs(ctx)
	if ids := jobIDs(t, db); !slices.Equal(ids, []string{"new-lookup", "running-lookup"}) {
		t.Errorf("with a day to keep: %v", ids)
	}
}

func jobIDs(t *testing.T, db *store.DB) []string {
	t.Helper()
	rows, err := db.Read().QueryContext(context.Background(), `SELECT id FROM jobs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}
