package analytics

import (
	"context"
	"testing"
	"time"

	"bithop/internal/storage"
)

func TestPipelineWorkerDrainsAndComputesPercentiles(t *testing.T) {
	store, err := storage.NewFileStore("")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(&storage.Link{
		ID:          1,
		OwnerID:     "owner-a",
		Code:        "abc123",
		Destination: "https://example.com",
		CreatedAt:   time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	pipe := NewPipeline(store, 2, 128)
	pipe.Start(ctx)

	chA, unsubA := pipe.Subscribe("owner-a")
	defer unsubA()
	chB, unsubB := pipe.Subscribe("owner-b")
	defer unsubB()

	for i := 1; i <= 20; i++ {
		pipe.EnqueueClick(ClickEvent{
			OwnerID:     "owner-a",
			Code:        "abc123",
			Destination: "https://example.com",
			Referrer:    "https://news.ycombinator.com/item?id=1",
			UserAgent:   "Mozilla/5.0 (iPhone)",
			CacheTier:   "L1",
			LatencyUS:   int64(i * 10),
			Timestamp:   time.Now().UTC(),
		})
	}

	cancel()
	pipe.Wait()

	got, err := store.GetByCode("abc123")
	if err != nil {
		t.Fatal(err)
	}
	if got.Clicks != 20 {
		t.Fatalf("expected 20 clicks drained, got %d", got.Clicks)
	}
	if got.Devices["mobile"] != 20 {
		t.Fatalf("expected mobile device count 20, got %+v", got.Devices)
	}

	if len(chA) == 0 {
		t.Fatal("expected owner-a subscriber to receive click events")
	}
	if len(chB) != 0 {
		t.Fatalf("owner-b subscriber must not receive owner-a events, got %d", len(chB))
	}

	lat := pipe.Latency()
	if lat.Samples != 20 || lat.P99US < lat.P50US {
		t.Fatalf("unexpected latency percentiles: %+v", lat)
	}
}
