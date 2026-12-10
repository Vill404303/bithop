package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

var (
	ErrNotFound      = errors.New("short link not found")
	ErrAlreadyExists = errors.New("short code already exists")
	ErrExpired       = errors.New("short link has expired")
	ErrForbidden     = errors.New("link does not belong to this workspace")
)

type ClickRecord struct {
	Timestamp time.Time `json:"timestamp"`
	Referrer  string    `json:"referrer"`
	Device    string    `json:"device"`
	CacheTier string    `json:"cache_tier"`
	LatencyUS int64     `json:"latency_us"`
}

type Link struct {
	ID          int64          `json:"id"`
	OwnerID     string         `json:"owner_id"`
	Code        string         `json:"code"`
	Destination string         `json:"destination"`
	CustomAlias bool           `json:"custom_alias"`
	CreatedAt   time.Time      `json:"created_at"`
	ExpiresAt   *time.Time     `json:"expires_at,omitempty"`
	Clicks      int64          `json:"clicks"`
	LastClickAt *time.Time     `json:"last_click_at,omitempty"`
	Referrers   map[string]int `json:"referrers"`
	Devices     map[string]int `json:"devices"`
	RecentHits  []ClickRecord  `json:"recent_hits"`
}

func (l *Link) IsExpired(now time.Time) bool {
	return l.ExpiresAt != nil && now.After(*l.ExpiresAt)
}

func (l *Link) Clone() *Link {
	cp := *l
	cp.Referrers = make(map[string]int, len(l.Referrers))
	for k, v := range l.Referrers {
		cp.Referrers[k] = v
	}
	cp.Devices = make(map[string]int, len(l.Devices))
	for k, v := range l.Devices {
		cp.Devices[k] = v
	}
	cp.RecentHits = make([]ClickRecord, len(l.RecentHits))
	copy(cp.RecentHits, l.RecentHits)
	return &cp
}

type Repository interface {
	Create(link *Link) error
	GetByCode(code string) (*Link, error)
	List(limit int) []*Link
	ListByOwner(ownerID string, limit int) []*Link
	Delete(code string) error
	DeleteByOwner(code, ownerID string) error
	RecordClick(code string, rec ClickRecord) error
	Count() int
	CountByOwner(ownerID string) int
}

// FileStore keeps links in memory for sub-millisecond reads and flushes snapshots
// atomically via temp-file rename so local deployments survive restarts without external DB setup.
type FileStore struct {
	mu       sync.RWMutex
	filePath string
	links    map[string]*Link
	dirty    bool
}

type diskSnapshot struct {
	Version int     `json:"version"`
	SavedAt string  `json:"saved_at"`
	Links   []*Link `json:"links"`
}

func NewFileStore(filePath string) (*FileStore, error) {
	fs := &FileStore{
		filePath: filePath,
		links:    make(map[string]*Link),
	}
	if filePath != "" {
		if err := fs.load(); err != nil {
			return nil, err
		}
	}
	return fs, nil
}

func (s *FileStore) Create(link *Link) error {
	s.mu.Lock()
	if existing, ok := s.links[link.Code]; ok {
		if !existing.IsExpired(time.Now()) {
			s.mu.Unlock()
			return ErrAlreadyExists
		}
	}
	if link.Referrers == nil {
		link.Referrers = make(map[string]int)
	}
	if link.Devices == nil {
		link.Devices = make(map[string]int)
	}
	s.links[link.Code] = link.Clone()
	s.dirty = true
	err := s.persistLocked()
	s.mu.Unlock()
	return err
}

func (s *FileStore) GetByCode(code string) (*Link, error) {
	s.mu.RLock()
	link, ok := s.links[code]
	if !ok {
		s.mu.RUnlock()
		return nil, ErrNotFound
	}
	if link.IsExpired(time.Now()) {
		s.mu.RUnlock()
		return nil, ErrExpired
	}
	cp := link.Clone()
	s.mu.RUnlock()
	return cp, nil
}

func (s *FileStore) List(limit int) []*Link {
	return s.listFiltered("", limit)
}

func (s *FileStore) ListByOwner(ownerID string, limit int) []*Link {
	if ownerID == "" {
		return []*Link{}
	}
	return s.listFiltered(ownerID, limit)
}

func (s *FileStore) listFiltered(ownerID string, limit int) []*Link {
	s.mu.RLock()
	now := time.Now()
	out := make([]*Link, 0, len(s.links))
	for _, l := range s.links {
		if l.IsExpired(now) {
			continue
		}
		if ownerID != "" && l.OwnerID != ownerID {
			continue
		}
		out = append(out, l.Clone())
	}
	s.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *FileStore) Delete(code string) error {
	s.mu.Lock()
	if _, ok := s.links[code]; !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	delete(s.links, code)
	s.dirty = true
	err := s.persistLocked()
	s.mu.Unlock()
	return err
}

func (s *FileStore) DeleteByOwner(code, ownerID string) error {
	s.mu.Lock()
	link, ok := s.links[code]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	if link.OwnerID != ownerID {
		s.mu.Unlock()
		return ErrForbidden
	}
	delete(s.links, code)
	s.dirty = true
	err := s.persistLocked()
	s.mu.Unlock()
	return err
}

func (s *FileStore) RecordClick(code string, rec ClickRecord) error {
	s.mu.Lock()
	link, ok := s.links[code]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	link.Clicks++
	ts := rec.Timestamp
	link.LastClickAt = &ts
	if rec.Referrer == "" {
		rec.Referrer = "direct"
	}
	if rec.Device == "" {
		rec.Device = "desktop"
	}
	link.Referrers[rec.Referrer]++
	link.Devices[rec.Device]++
	link.RecentHits = append(link.RecentHits, rec)
	if len(link.RecentHits) > 30 {
		link.RecentHits = link.RecentHits[len(link.RecentHits)-30:]
	}
	s.dirty = true
	s.mu.Unlock()
	return nil
}

func (s *FileStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	return s.persistLocked()
}

func (s *FileStore) Count() int {
	return s.countFiltered("")
}

func (s *FileStore) CountByOwner(ownerID string) int {
	if ownerID == "" {
		return 0
	}
	return s.countFiltered(ownerID)
}

func (s *FileStore) countFiltered(ownerID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now()
	n := 0
	for _, l := range s.links {
		if l.IsExpired(now) {
			continue
		}
		if ownerID != "" && l.OwnerID != ownerID {
			continue
		}
		n++
	}
	return n
}

func (s *FileStore) load() error {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var snap diskSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	for _, l := range snap.Links {
		if l.Referrers == nil {
			l.Referrers = make(map[string]int)
		}
		if l.Devices == nil {
			l.Devices = make(map[string]int)
		}
		s.links[l.Code] = l
	}
	return nil
}

func (s *FileStore) persistLocked() error {
	if s.filePath == "" {
		s.dirty = false
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0o755); err != nil {
		return err
	}
	links := make([]*Link, 0, len(s.links))
	for _, l := range s.links {
		links = append(links, l)
	}
	snap := diskSnapshot{
		Version: 1,
		SavedAt: time.Now().UTC().Format(time.RFC3339),
		Links:   links,
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := s.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.filePath); err != nil {
		return err
	}
	s.dirty = false
	return nil
}
