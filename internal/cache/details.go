package cache

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"log"
	"time"

	"mangahub/internal/contracts"
)

// Details coordinates cache-aside reads and release invalidation in one backend.
// Fixed stripes bound memory and prevent a concurrent miss from refilling an old
// chapter count after an update. Unrelated keys can occasionally share a stripe.
type Details struct {
	store   Store
	ttl     time.Duration
	stripes [64]stripe
}
type stripe struct {
	gate        chan struct{}
	bypassUntil time.Time
}

func NewDetails(store Store, ttl time.Duration) *Details {
	if store == nil || ttl < time.Millisecond {
		return nil
	}
	d := &Details{store: store, ttl: ttl}
	for i := range d.stripes {
		d.stripes[i].gate = make(chan struct{}, 1)
	}
	return d
}
func Key(id string) string { return "mangahub:manga:v1:" + id }
func (d *Details) acquire(ctx context.Context, id string) (*stripe, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	s := &d.stripes[h.Sum32()%uint32(len(d.stripes))]
	select {
	case s.gate <- struct{}{}:
		return s, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (s *stripe) release() { <-s.gate }

type Loader func(context.Context, string) (contracts.Manga, error)
type Updater func(context.Context, string, int32) (contracts.Manga, int, error)

// Read never caches errors and treats Redis failures or corrupt data as misses.
func (d *Details) Read(ctx context.Context, id string, load Loader) (contracts.Manga, bool, error) {
	if d == nil {
		m, e := load(ctx, id)
		return m, false, e
	}
	s, e := d.acquire(ctx, id)
	if e != nil {
		m, e := load(ctx, id)
		return m, false, e
	}
	defer s.release()
	bypass := time.Now().Before(s.bypassUntil)
	if !bypass {
		raw, found, e := d.store.Get(ctx, Key(id))
		if e == nil && found {
			var m contracts.Manga
			if json.Unmarshal(raw, &m) == nil && m.ID == id && m.Title != "" && m.TotalChapters >= 0 {
				return m, true, nil
			}
		}
	}
	m, e := load(ctx, id)
	if e != nil {
		return m, false, e
	}
	if !bypass {
		if raw, e := json.Marshal(m); e == nil {
			_ = d.store.Set(ctx, Key(id), raw, d.ttl)
		}
	}
	return m, false, nil
}

// Update invalidates after every successful RPC, including a successful no-op.
// If DEL fails, bypass the stripe for a full TTL to avoid stale reads when Redis
// recovers. This is a single-backend guarantee, not a distributed lock.
func (d *Details) Update(ctx context.Context, id string, chapter int32, update Updater) (contracts.Manga, int, error) {
	if d == nil {
		return update(ctx, id, chapter)
	}
	s, e := d.acquire(ctx, id)
	if e != nil {
		return contracts.Manga{}, 0, e
	}
	defer s.release()
	m, previous, e := update(ctx, id, chapter)
	// On ambiguous RPC errors, invalidate conservatively as the remote commit may
	// have succeeded before the response was lost.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err := d.store.Delete(cleanup, Key(id)); err != nil {
		s.bypassUntil = time.Now().Add(d.ttl)
		log.Printf("cache: invalidation failed; temporarily bypassing cache: %v", err)
	}
	return m, previous, e
}
