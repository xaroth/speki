package knowledge

import (
	"sync"
	"time"
)

// Each user's query time: a burst, then a steady share. A user looping slow queries holds a sixth of one
// of the sandbox's slots, so a handful of accounts can't lock everyone else out of query.
const (
	queryBurst = 10 * time.Second
	queryRate  = 1.0 / 6 // seconds of query time a user regains per second
	// budgetSweep is the map size past which charge drops users whose time has fully come back.
	budgetSweep = 256
)

// queryBudget is a leaky bucket per user: it fills with the time their queries ran and drains at rate. A
// user whose bucket is past burst waits until it drains back to it. The zero value isn't usable: see
// newQueryBudget.
type queryBudget struct {
	burst time.Duration
	rate  float64
	now   func() time.Time

	mu   sync.Mutex
	used map[int64]spent
}

type spent struct {
	d  time.Duration
	at time.Time
}

func newQueryBudget() *queryBudget {
	return &queryBudget{burst: queryBurst, rate: queryRate, now: time.Now, used: map[int64]spent{}}
}

// left is what remains of s at now, after draining.
func (q *queryBudget) left(s spent, now time.Time) time.Duration {
	return max(s.d-time.Duration(float64(now.Sub(s.at))*q.rate), 0)
}

// wait is how long user must wait before their next query, zero when they may run one now.
func (q *queryBudget) wait(user int64) time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	over := q.left(q.used[user], q.now()) - q.burst
	if over <= 0 {
		return 0
	}
	return time.Duration(float64(over) / q.rate)
}

// charge adds the time a query of user's ran.
func (q *queryBudget) charge(user int64, took time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	q.used[user] = spent{d: q.left(q.used[user], now) + took, at: now}
	if len(q.used) > budgetSweep {
		for k, s := range q.used {
			if q.left(s, now) == 0 {
				delete(q.used, k)
			}
		}
	}
}
