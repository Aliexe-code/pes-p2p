// Package memscan is a READ-ONLY process memory scanner to find
// PES 2013 live state (score/clock/ball) addresses. It never writes
// to the game. Workflow: snapshot, change one thing in game (goal,
// minute passes), snapshot again, diff narrows candidate offsets.
// Addresses are per-patch; both PCs must run identical PES build.
package memscan

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

type Kind string

const (
	Int32   Kind = "i32"
	Float32 Kind = "f32"
)

// Find returns offsets where value occurs (4-byte aligned).
func Find(data []byte, kind Kind, value float64) []int {
	var out []int
	for off := 0; off+4 <= len(data); off += 4 {
		if match(data[off:], kind, value) {
			out = append(out, off)
		}
	}
	return out
}

func match(b []byte, kind Kind, value float64) bool {
	switch kind {
	case Int32:
		return int32(binary.LittleEndian.Uint32(b)) == int32(value)
	case Float32:
		return math.Float32frombits(binary.LittleEndian.Uint32(b)) == float32(value)
	}
	return false
}

func read(b []byte, kind Kind) float64 {
	if kind == Float32 {
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	}
	return float64(int32(binary.LittleEndian.Uint32(b)))
}

// Narrow keeps candidate offsets whose value changed from old to
// new exactly as expected (e.g. score 0 -> 1, clock increased).
func Narrow(before, after []byte, candidates []int, kind Kind, oldVal, newVal float64) []int {
	var out []int
	for _, off := range candidates {
		if off+4 > len(before) || off+4 > len(after) {
			continue
		}
		if read(before[off:], kind) == oldVal && read(after[off:], kind) == newVal {
			out = append(out, off)
		}
	}
	sort.Ints(out)
	return out
}

// ChangedRanges summarises differing 4-byte cells between snapshots.
func ChangedCount(before, after []byte) int {
	n := 0
	for off := 0; off+4 <= len(before) && off+4 <= len(after); off += 4 {
		if binary.LittleEndian.Uint32(before[off:]) != binary.LittleEndian.Uint32(after[off:]) {
			n++
		}
	}
	return n
}

func ParseKind(s string) (Kind, error) {
	switch Kind(s) {
	case Int32, Float32:
		return Kind(s), nil
	}
	return "", fmt.Errorf("unknown scan type %q. Fix: use i32 (score/clock) or f32 (ball position)", s)
}
