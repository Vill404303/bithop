package idgen

import (
	"sync"
	"testing"
)

func TestSnowflakeUniquenessConcurrent(t *testing.T) {
	gen, err := NewSnowflake(7)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	const workers = 8
	const perWorker = 500
	ids := make(chan int64, workers*perWorker)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				id, genErr := gen.NextID()
				if genErr != nil {
					t.Errorf("NextID failed: %v", genErr)
					return
				}
				ids <- id
			}
		}()
	}
	wg.Wait()
	close(ids)

	seen := make(map[int64]struct{}, workers*perWorker)
	for id := range ids {
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate snowflake ID generated: %d", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("expected %d unique IDs, got %d", workers*perWorker, len(seen))
	}
}

func TestInvalidNodeID(t *testing.T) {
	if _, err := NewSnowflake(-1); err == nil {
		t.Fatal("expected error for negative node ID")
	}
	if _, err := NewSnowflake(1024); err == nil {
		t.Fatal("expected error for node ID above 1023")
	}
}

func TestNextCodeFormat(t *testing.T) {
	gen, err := NewSnowflake(1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	code, id, err := gen.NextCode()
	if err != nil {
		t.Fatalf("NextCode failed: %v", err)
	}
	if id <= 0 {
		t.Fatalf("expected positive ID, got %d", id)
	}
	if len(code) < 6 || len(code) > 8 {
		t.Fatalf("unexpected short code length %d (%q)", len(code), code)
	}
}

func BenchmarkSnowflakeNextCode(b *testing.B) {
	gen, err := NewSnowflake(1)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, err := gen.NextCode(); err != nil {
			b.Fatal(err)
		}
	}
}
