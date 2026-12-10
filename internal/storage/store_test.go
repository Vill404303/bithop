package storage

import (
	"path/filepath"
	"testing"
	"time"
)

func TestFileStoreCRUDAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bithop.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatalf("NewFileStore failed: %v", err)
	}

	link := &Link{
		ID:          101,
		Code:        "go-docs",
		Destination: "https://go.dev/doc/",
		CustomAlias: true,
		CreatedAt:   time.Now().UTC(),
	}
	if err := store.Create(link); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := store.Create(link); err != ErrAlreadyExists {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}

	if err := store.RecordClick("go-docs", ClickRecord{
		Timestamp: time.Now().UTC(),
		Referrer:  "github.com",
		Device:    "desktop",
		CacheTier: "L1",
		LatencyUS: 42,
	}); err != nil {
		t.Fatalf("RecordClick failed: %v", err)
	}
	if err := store.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	reloaded, err := NewFileStore(path)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	got, err := reloaded.GetByCode("go-docs")
	if err != nil {
		t.Fatalf("GetByCode failed after reload: %v", err)
	}
	if got.Clicks != 1 || got.Referrers["github.com"] != 1 {
		t.Fatalf("expected persisted click data, got %+v", got)
	}
}

func TestFileStoreExpiry(t *testing.T) {
	store, err := NewFileStore("")
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute)
	if err := store.Create(&Link{
		ID:          202,
		Code:        "expired1",
		Destination: "https://example.com",
		CreatedAt:   time.Now().Add(-2 * time.Minute),
		ExpiresAt:   &past,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetByCode("expired1"); err != ErrExpired {
		t.Fatalf("expected ErrExpired, got %v", err)
	}
}
