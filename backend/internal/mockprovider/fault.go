package mockprovider

import (
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"time"
)

// FaultKind is the failure that the mock injects into one request.
type FaultKind int

const (
	FaultNone FaultKind = iota
	// Fault429 answers 429 with Retry-After. Nothing is stored.
	Fault429
	// Fault5xx answers 503 after the delay. Nothing is stored.
	Fault5xx
	// FaultLost stores the message, then drops the connection without a response (D-07).
	FaultLost
)

// Decision is the fault and the delay of one request.
type Decision struct {
	Kind  FaultKind
	Delay time.Duration
}

// FaultFunc decides for the n-th request (from 1) of an idempotency key.
type FaultFunc func(key string, n int) Decision

// Decide is the seeded fault function (D-09). It is a pure function of (seed, key, n).
// The result does not depend on request order or on concurrency, so a test with a fixed seed is deterministic.
func (c Config) Decide(key string, n int) Decision {
	sum := sha256.Sum256([]byte(strconv.FormatUint(c.Seed, 10) + "|" + key + "|" + strconv.Itoa(n)))
	roll := unit(binary.BigEndian.Uint64(sum[0:8]))
	spread := unit(binary.BigEndian.Uint64(sum[8:16]))

	var d Decision
	switch {
	case roll < c.Rate429:
		d.Kind = Fault429
		return d // a 429 answers at once
	case roll < c.Rate429+c.Rate5xx:
		d.Kind = Fault5xx
	case roll < c.Rate429+c.Rate5xx+c.RateLost:
		d.Kind = FaultLost
	}
	d.Delay = c.DelayMin + time.Duration(spread*float64(c.DelayMax-c.DelayMin))
	return d
}

// unit maps 64 random bits to [0, 1).
func unit(u uint64) float64 { return float64(u>>11) / (1 << 53) }

// messageID is the provider id of a key. It is fixed for the seed, so tests can predict it.
func (c Config) messageID(key string) string {
	sum := sha256.Sum256([]byte("id|" + strconv.FormatUint(c.Seed, 10) + "|" + key))
	return "mock-" + hex(sum[:12])
}

func hex(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, v := range b {
		out = append(out, digits[v>>4], digits[v&0xf])
	}
	return string(out)
}
