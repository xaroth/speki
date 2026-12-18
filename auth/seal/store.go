package seal

import (
	"context"
	"time"
)

// kv is a store whose values a Store seals.
type kv interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	SetNX(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error)
	Release(ctx context.Context, key string, value []byte) error
}

// Store seals what Set stores and opens what Get returns, so whoever can write to the store underneath
// can't forge or move values. A value that doesn't open, was stored under another key, or has expired
// reads as missing, so values sealed with a key since removed from the keyring are cache misses. SetNX and
// Release pass through: they hold lock owners, which aren't trusted.
type Store struct {
	next    kv
	keys    *Keyring
	purpose Purpose
}

// NewStore seals the values of next for purpose p.
func NewStore(next kv, keys *Keyring, p Purpose) *Store {
	return &Store{next: next, keys: keys, purpose: p}
}

type stored struct {
	Key   string `json:"k"`
	Value []byte `json:"v"`
}

// Get returns the value of key, and whether there is one that opens.
func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	raw, ok, err := s.next.Get(ctx, key)
	if err != nil || !ok {
		return nil, false, err
	}
	var v stored
	if !s.open(raw, &v) || v.Key != key {
		return nil, false, nil
	}
	return v.Value, true, nil
}

// open reports whether raw opens into v. Whatever the reason it doesn't, the value is a miss.
func (s *Store) open(raw []byte, v *stored) bool {
	return s.keys.Open(s.purpose, string(raw), v) == nil
}

// Set seals value under key, valid for ttl.
func (s *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	sealed, err := s.keys.Seal(s.purpose, stored{Key: key, Value: value}, s.keys.now().Add(ttl))
	if err != nil {
		return err
	}
	return s.next.Set(ctx, key, []byte(sealed), ttl)
}

// SetNX stores value as it is.
func (s *Store) SetNX(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	return s.next.SetNX(ctx, key, value, ttl)
}

// Release passes through.
func (s *Store) Release(ctx context.Context, key string, value []byte) error {
	return s.next.Release(ctx, key, value)
}
