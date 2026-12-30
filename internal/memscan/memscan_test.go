package memscan

import (
	"encoding/binary"
	"math"
	"testing"
)

func putI32(b []byte, off int, v int32) { binary.LittleEndian.PutUint32(b[off:], uint32(v)) }
func putF32(b []byte, off int, v float32) {
	binary.LittleEndian.PutUint32(b[off:], math.Float32bits(v))
}

func TestFindAndNarrowScore(t *testing.T) {
	before := make([]byte, 64)
	after := make([]byte, 64)
	putI32(before, 8, 0)
	putI32(before, 16, 0)
	putI32(before, 24, 2)
	copy(after, before)
	putI32(after, 16, 1) // goal: only offset 16 changed 0->1
	cands := Find(before, Int32, 0)
	got := Narrow(before, after, cands, Int32, 0, 1)
	if len(got) != 1 || got[0] != 16 {
		t.Fatalf("narrow %v cands %v", got, cands)
	}
	putF32(before, 32, 52.5)
	if got := Find(before, Float32, 52.5); len(got) != 1 || got[0] != 32 {
		t.Fatalf("f32 find %v", got)
	}
	if ChangedCount(before, after) < 1 {
		t.Fatal("changed count")
	}
}
