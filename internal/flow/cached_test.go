package flow

import (
	"database/sql"
	"testing"
	"time"
)

// A build does not hold the cache: another database's index and Ready answer
// meanwhile; a second caller of the same build waits for it and gets it; a
// database let go during its build does not keep the index.
func TestCachedBuildsOutsideTheLock(t *testing.T) {
	a, b := new(sql.DB), new(sql.DB)
	t.Cleanup(func() { Forget(a); Forget(b) })
	release := make(chan struct{})
	builds := 0
	slow := func() (*index, error) { builds++; <-release; return &index{}, nil }
	first := make(chan *index)
	go func() { ix, _ := cached(false, slot{a, true}, "k1", slow); first <- ix }()
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		cache.Lock()
		n := len(cache.building)
		cache.Unlock()
		if n == 1 {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("the build did not start")
		}
	}
	other := make(chan struct{})
	go func() {
		_, _ = cached(false, slot{b, true}, "k1", func() (*index, error) { return &index{}, nil })
		close(other)
	}()
	select {
	case <-other:
	case <-time.After(5 * time.Second):
		t.Fatal("another database's index waited for the build")
	}
	second := make(chan *index)
	go func() { ix, _ := cached(false, slot{a, true}, "k1", slow); second <- ix }()
	time.Sleep(20 * time.Millisecond)
	close(release)
	x, y := <-first, <-second
	if x == nil || x != y || builds != 1 {
		t.Fatalf("same build shared: %p %p, %d builds", x, y, builds)
	}

	// let go while building: not kept
	release2 := make(chan struct{})
	done := make(chan struct{})
	go func() {
		_, _ = cached(false, slot{b, false}, "k2", func() (*index, error) { <-release2; return &index{}, nil })
		close(done)
	}()
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		cache.Lock()
		_, on := cache.building[buildKey{false, slot{b, false}, "k2"}]
		cache.Unlock()
		if on {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("the second build did not start")
		}
	}
	Forget(b)
	close(release2)
	<-done
	cache.Lock()
	defer cache.Unlock()
	if cache.byDB[slot{b, false}] != nil {
		t.Fatal("an index of a database let go during its build was kept")
	}
}
