package cache

import (
	"context"
	"errors"
	"mangahub/internal/contracts"
	"testing"
	"time"
)

type memoryStore struct {
	value  []byte
	expiry time.Time
	down   bool
}

func (s *memoryStore) Get(_ context.Context, _ string) ([]byte, bool, error) {
	if s.down {
		return nil, false, errors.New("offline")
	}
	return s.value, s.value != nil && time.Now().Before(s.expiry), nil
}
func (s *memoryStore) Set(_ context.Context, _ string, v []byte, ttl time.Duration) error {
	if s.down {
		return errors.New("offline")
	}
	s.value = v
	s.expiry = time.Now().Add(ttl)
	return nil
}
func (s *memoryStore) Delete(_ context.Context, _ string) error {
	if s.down {
		return errors.New("offline")
	}
	s.value = nil
	return nil
}
func TestDetailsTTL(t *testing.T) {
	s := &memoryStore{}
	d := NewDetails(s, 100*time.Millisecond)
	calls := 0
	load := func(context.Context, string) (contracts.Manga, error) {
		calls++
		return contracts.Manga{ID: "m", Title: "M", TotalChapters: 1}, nil
	}
	ctx := context.Background()
	for _, want := range []bool{false, true} {
		_, hit, e := d.Read(ctx, "m", load)
		if e != nil || hit != want {
			t.Fatalf("hit %v err %v", hit, e)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	time.Sleep(130 * time.Millisecond)
	if _, hit, e := d.Read(ctx, "m", load); hit || e != nil || calls != 2 {
		t.Fatalf("expiry: %v %v %d", hit, e, calls)
	}
	t.Log("MISS -> HIT -> TTL expiry -> MISS")
}
func TestDetailsInvalidationFailure(t *testing.T) {
	s := &memoryStore{}
	d := NewDetails(s, time.Second)
	ctx := context.Background()
	chapter := 1
	load := func(context.Context, string) (contracts.Manga, error) {
		return contracts.Manga{ID: "m", Title: "M", TotalChapters: chapter}, nil
	}
	_, _, _ = d.Read(ctx, "m", load)
	s.down = true
	_, _, e := d.Update(ctx, "m", 2, func(context.Context, string, int32) (contracts.Manga, int, error) {
		chapter = 2
		m, e := load(ctx, "m")
		return m, 1, e
	})
	if e != nil {
		t.Fatal(e)
	}
	s.down = false
	m, hit, e := d.Read(ctx, "m", load)
	if e != nil || hit || m.TotalChapters != 2 {
		t.Fatalf("stale read: %+v %v %v", m, hit, e)
	}
	t.Log("failed DEL and Redis recovery: stale cached chapter bypassed")
}

func TestDetailsConcurrentRelease(t *testing.T) {
	s := &memoryStore{}
	d := NewDetails(s, 30*time.Second)
	ctx := context.Background()
	entered, resume := make(chan struct{}), make(chan struct{})
	readDone := make(chan error, 1)
	updateDone := make(chan error, 1)
	go func() {
		_, _, e := d.Read(ctx, "m", func(context.Context, string) (contracts.Manga, error) {
			close(entered)
			<-resume
			return contracts.Manga{ID: "m", Title: "M", TotalChapters: 1}, nil
		})
		readDone <- e
	}()
	<-entered
	go func() {
		_, _, e := d.Update(ctx, "m", 2, func(context.Context, string, int32) (contracts.Manga, int, error) {
			return contracts.Manga{ID: "m", Title: "M", TotalChapters: 2}, 1, nil
		})
		updateDone <- e
	}()
	close(resume)
	if e := <-readDone; e != nil {
		t.Fatal(e)
	}
	if e := <-updateDone; e != nil {
		t.Fatal(e)
	}
	m, hit, e := d.Read(ctx, "m", func(context.Context, string) (contracts.Manga, error) {
		return contracts.Manga{ID: "m", Title: "M", TotalChapters: 2}, nil
	})
	if e != nil || hit || m.TotalChapters != 2 {
		t.Fatalf("stale refill: %+v %v %v", m, hit, e)
	}
	t.Log("concurrent cache fill and release serialized; old chapter not retained")
}
