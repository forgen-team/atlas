// Package id makes ULID text ids (48-bit milliseconds + 80 random bits,
// Crockford base32) and the UTC ISO timestamps used across the schema.
package id

import (
	"crypto/rand"
	"time"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// New returns a 26-character ULID. Ids sort by creation time (to the millisecond).
func New() string {
	var b [16]byte
	ms := uint64(time.Now().UnixMilli())
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	// crypto/rand.Read never returns an error (Go 1.24+); it panics instead.
	_, _ = rand.Read(b[6:])
	var out [26]byte
	// 128 bits → 26 base32 digits, most significant first (the top digit holds 3 bits).
	// Start with 2 zero bits so the total (130) is a multiple of 5. Only the
	// low bits of acc are read, so shifting older bits out is harmless.
	var acc uint64
	bits, pos := 2, 0
	for _, x := range b {
		acc = acc<<8 | uint64(x)
		bits += 8
		for bits >= 5 {
			bits -= 5
			out[pos] = crockford[(acc>>uint(bits))&31]
			pos++
		}
	}
	return string(out[:])
}

// Now is the current UTC time as ISO text with milliseconds.
func Now() string { return Time(time.Now()) }

// Time formats t like Now.
func Time(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
