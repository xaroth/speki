package knowledge

import (
	"testing"
	"time"
)

func TestQueryBudget(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	q := newQueryBudget()
	q.now = func() time.Time { return now }

	for range 3 { // three timed-out queries fit the burst
		if w := q.wait(1); w != 0 {
			t.Fatalf("within the burst: got wait %s, want 0", w)
		}
		q.charge(1, 3*time.Second)
	}
	q.charge(1, 3*time.Second) // 12s used, 2s past the burst
	if got, want := q.wait(1), 12*time.Second; got != want {
		t.Errorf("past the burst: got wait %s, want %s", got, want)
	}
	if w := q.wait(2); w != 0 {
		t.Errorf("another user: got wait %s, want 0", w)
	}
	now = now.Add(12 * time.Second)
	if w := q.wait(1); w != 0 {
		t.Errorf("after the wait: got %s, want 0", w)
	}
}

// Users whose time has come back are dropped once the map grows, so it stays bounded.
func TestQueryBudgetSweep(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	q := newQueryBudget()
	q.now = func() time.Time { return now }
	for user := range int64(budgetSweep) {
		q.charge(user, time.Second)
	}
	now = now.Add(time.Minute)
	q.charge(-1, time.Second)
	if len(q.used) != 1 {
		t.Errorf("got %d users kept, want 1", len(q.used))
	}
}
