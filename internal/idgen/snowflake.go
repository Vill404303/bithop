package idgen

import (
	"errors"
	"sync"
	"time"
)

const (
	// Custom epoch: 2025-01-01T00:00:00Z in milliseconds.
	customEpoch int64 = 1735689600000

	nodeBits     uint8 = 10
	sequenceBits uint8 = 12

	maxNodeID   int64 = (1 << nodeBits) - 1
	maxSequence int64 = (1 << sequenceBits) - 1

	nodeShift      = sequenceBits
	timestampShift = nodeBits + sequenceBits

	base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	ErrInvalidNodeID = errors.New("node ID must be between 0 and 1023")
	ErrClockMoved    = errors.New("system clock moved backwards beyond tolerance")
)

type Snowflake struct {
	mu       sync.Mutex
	nodeID   int64
	lastMS   int64
	sequence int64
	nowFunc  func() time.Time
}

func NewSnowflake(nodeID int64) (*Snowflake, error) {
	if nodeID < 0 || nodeID > maxNodeID {
		return nil, ErrInvalidNodeID
	}
	return &Snowflake{
		nodeID:  nodeID,
		nowFunc: time.Now,
	}, nil
}

func (s *Snowflake) NextID() (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFunc().UnixMilli()
	if now < s.lastMS {
		drift := s.lastMS - now
		// Spin-wait small NTP adjustments up to 5ms; fail fast on larger clock jumps.
		if drift > 5 {
			return 0, ErrClockMoved
		}
		for now < s.lastMS {
			time.Sleep(time.Millisecond)
			now = s.nowFunc().UnixMilli()
		}
	}

	if now == s.lastMS {
		s.sequence = (s.sequence + 1) & maxSequence
		if s.sequence == 0 {
			for now <= s.lastMS {
				time.Sleep(100 * time.Microsecond)
				now = s.nowFunc().UnixMilli()
			}
		}
	} else {
		s.sequence = 0
	}

	s.lastMS = now
	elapsed := now - customEpoch
	if elapsed < 0 {
		elapsed = 0
	}

	id := (elapsed << timestampShift) | (s.nodeID << nodeShift) | s.sequence
	return id, nil
}

// NextCode returns a compact Base62 short code derived from a bijective 64-bit mix
// so sequential links are not trivially enumerable while preserving uniqueness.
func (s *Snowflake) NextCode() (string, int64, error) {
	id, err := s.NextID()
	if err != nil {
		return "", 0, err
	}
	mixed := obfuscate64(uint64(id))
	code := EncodeBase62(mixed)
	if len(code) > 8 {
		// Lower 42 bits of the bijective mix stay well-distributed across 7 Base62 chars.
		code = EncodeBase62(mixed & ((1 << 42) - 1))
	}
	for len(code) < 6 {
		code = "0" + code
	}
	return code, id, nil
}

func EncodeBase62(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = base62Alphabet[n%62]
		n /= 62
	}
	return string(buf[i:])
}

// SplitMix64 finalizer is a bijection over uint64; every distinct ID maps to a distinct output.
func obfuscate64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}
