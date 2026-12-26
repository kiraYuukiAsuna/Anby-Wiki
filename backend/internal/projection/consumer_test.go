package projection

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Both consumers use the same private session so the fixture never touches real events.
func TestReclaimedOutboxRejectsStaleWorker(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TEMP TABLE outbox_event (LIKE public.outbox_event INCLUDING DEFAULTS)")
	exec("INSERT INTO outbox_event (id,aggregate_type,aggregate_id,event_type) VALUES (gen_random_uuid(),'page',gen_random_uuid(),'test')")
	first, second := New(pool, Config{}), New(pool, Config{})
	claim := func(c *Consumer) Event {
		t.Helper()
		events, err := c.claimBatch(ctx)
		if err != nil || len(events) != 1 {
			t.Fatalf("claim: %v events, %v", len(events), err)
		}
		return events[0]
	}
	old := claim(first)
	exec("UPDATE outbox_event SET claimed_at=now()-interval '1 hour'")
	current := claim(second)
	if old.ID != current.ID || current.ID == uuid.Nil || old.IdempotencyKey != current.IdempotencyKey {
		t.Fatal("reclaim changed identity")
	}
	if err := first.RenewLease(ctx, old); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("stale renewal: %v", err)
	}
	assertStatus := func(want string) {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, "SELECT status FROM outbox_event").Scan(&got); err != nil || got != want {
			t.Fatalf("got %q, want %q: %v", got, want, err)
		}
	}
	first.fail(ctx, old, errors.New("late failure"))
	assertStatus("claimed")
	first.markDone(ctx, old)
	assertStatus("claimed")
	if err := second.RenewLease(ctx, current); err != nil {
		t.Fatal(err)
	}
	second.markDone(ctx, current)
	assertStatus("done")
}
