package seal

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

type oneKV map[string][]byte

func (m oneKV) Get(_ context.Context, key string) ([]byte, bool, error) {
	v, ok := m[key]
	return v, ok, nil
}

func (m oneKV) Set(_ context.Context, key string, value []byte, _ time.Duration) error {
	m[key] = value
	return nil
}

func (oneKV) SetNX(context.Context, string, []byte, time.Duration) (bool, error) { return true, nil }

func (oneKV) Release(context.Context, string, []byte) error { return nil }

func testKeyring(tb testing.TB) *Keyring {
	tb.Helper()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	k, err := SingleKey(base64.StdEncoding.EncodeToString(b))
	if err != nil {
		tb.Fatalf("SingleKey: %v", err)
	}
	return k
}

func TestStoreCountsUnopened(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const p = Purpose("test-unopened") // its own label values, so other tests don't move the counts
	kv := oneKV{}
	k := testKeyring(t)
	s := NewStore(kv, k, p)
	now := time.Now()
	k.now = func() time.Time { return now }

	_ = s.Set(ctx, "one", []byte("1"), time.Minute)
	kv["moved"] = kv["one"]
	kv["plain"] = []byte("1")
	other := NewStore(kv, testKeyring(t), p) // another instance's keyring
	for _, key := range []string{"one", "moved", "plain"} {
		_, _, _ = other.Get(ctx, key)
	}
	_, _, _ = s.Get(ctx, "moved")
	now = now.Add(time.Hour)
	_, _, _ = s.Get(ctx, "one")

	for reason, want := range map[string]float64{"invalid": 3, "moved": 1, "expired": 1} {
		if got := counted(t, string(p), reason); got != want {
			t.Errorf("%s: got %v, want %v", reason, got, want)
		}
	}
}

// counted reads speki_cache_unopened_total for purpose and reason.
func counted(tb testing.TB, purpose, reason string) float64 {
	tb.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		tb.Fatalf("Gather: %v", err)
	}
	for _, f := range families {
		if f.GetName() != "speki_cache_unopened_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			labels := map[string]string{}
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["purpose"] == purpose && labels["reason"] == reason {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}
