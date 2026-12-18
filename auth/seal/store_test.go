package seal_test

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/xaroth/speki/auth/seal"
)

// mapKV keeps values without expiring them, so only the sealed expiry counts.
type mapKV struct {
	mu     sync.Mutex
	values map[string][]byte
}

func newMapKV() *mapKV { return &mapKV{values: map[string][]byte{}} }

func (m *mapKV) Get(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[key]
	return v, ok, nil
}

func (m *mapKV) Set(_ context.Context, key string, value []byte, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key] = value
	return nil
}

func (m *mapKV) SetNX(_ context.Context, key string, value []byte, _ time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.values[key]; ok {
		return false, nil
	}
	m.values[key] = value
	return true, nil
}

func (m *mapKV) Release(_ context.Context, key string, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if string(m.values[key]) == string(value) {
		delete(m.values, key)
	}
	return nil
}

func TestStore(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	secret := newSecret(t)
	k := newKeyring(t, keyFile("a", secret))
	kv := newMapKV()
	s := seal.NewStore(kv, k, seal.PurposeAccessCache)

	if err := s.Set(ctx, "one", []byte(`{"member":true}`), time.Minute); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, ok, err := s.Get(ctx, "one")
	if err != nil || !ok || string(got) != `{"member":true}` {
		t.Fatalf("Get: got %q, %v, %v; want the stored value", got, ok, err)
	}
	if raw, _, _ := kv.Get(ctx, "one"); string(raw) == `{"member":true}` {
		t.Errorf("the store underneath holds the plain value")
	}

	sealed, _, _ := kv.Get(ctx, "one")
	tampered := []byte(string(sealed))
	tampered[len(tampered)-3] ^= 1
	otherPurpose, err := k.Seal(seal.PurposeGitHubCache, map[string]any{"k": "two", "v": 1}, time.Time{})
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	// What a writer to the store underneath can put there, none of which may read as a value.
	for name, raw := range map[string][]byte{
		"plain":         []byte(`{"member":true}`),
		"tampered":      tampered,
		"other key":     sealed, // copied from "one" to "two"
		"other purpose": []byte(otherPurpose),
	} {
		_ = kv.Set(ctx, "two", raw, time.Minute)
		if got, ok, err := s.Get(ctx, "two"); ok || err != nil {
			t.Errorf("%s: got %q, %v, %v; want a miss", name, got, ok, err)
		}
	}

	// Rotation: once the key that sealed a value leaves the keyring, the value is a miss.
	rotated := seal.NewStore(kv, newKeyring(t, keyFile("b", newSecret(t))), seal.PurposeAccessCache)
	if _, ok, err := rotated.Get(ctx, "one"); ok || err != nil {
		t.Errorf("after rotation: got %v, %v; want a miss", ok, err)
	}
	kept := seal.NewStore(kv, newKeyring(t, keyFile("b", newSecret(t), "a", secret)), seal.PurposeAccessCache)
	if _, ok, err := kept.Get(ctx, "one"); !ok || err != nil {
		t.Errorf("with the old key still listed: got %v, %v; want a hit", ok, err)
	}

	if err := s.Set(ctx, "three", []byte("not json"), time.Minute); err == nil {
		t.Errorf("Set of a value that isn't JSON: got nil error")
	}

	// Locks pass through.
	if ok, err := s.SetNX(ctx, "lock", []byte("me"), time.Minute); !ok || err != nil {
		t.Fatalf("SetNX: %v, %v", ok, err)
	}
	if raw, _, _ := kv.Get(ctx, "lock"); string(raw) != "me" {
		t.Errorf("lock holds %q, want me", raw)
	}
	if err := s.Release(ctx, "lock", []byte("me")); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, ok, _ := kv.Get(ctx, "lock"); ok {
		t.Errorf("lock still held after Release")
	}
}

func TestStoreExpires(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		kv := newMapKV()
		s := seal.NewStore(kv, newKeyring(t, keyFile("a", newSecret(t))), seal.PurposeAccessCache)
		if err := s.Set(ctx, "one", []byte("1"), 5*time.Minute); err != nil {
			t.Fatalf("Set: %v", err)
		}
		// Past the TTL and the keyring's clock skew, though the store underneath still has the value.
		time.Sleep(7 * time.Minute)
		if _, ok, err := s.Get(ctx, "one"); ok || err != nil {
			t.Errorf("got %v, %v; want a miss", ok, err)
		}
	})
}
