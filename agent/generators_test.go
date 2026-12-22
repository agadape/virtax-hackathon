package main

import (
	"math"
	"testing"
)

func TestUnstepUndoesStep(t *testing.T) {
	s0, s1 := uint64(0x9E3779B97F4A7C15), uint64(0xD1B54A32D192ED03)
	for range 10000 {
		n0, n1 := step(s0, s1)
		if unstep(n0, n1) != s0 || n0 != s1 {
			t.Fatalf("%x %x", s0, s1)
		}
		s0, s1 = n0, n1
	}
}

func TestDoubleIsBelowOne(t *testing.T) {
	for _, shift := range []uint8{11, 12} {
		if f := math.Float64frombits(double(math.MaxUint64, shift)); !(f < 1) {
			t.Fatal(shift, f)
		}
		if double(0, shift) != 0 {
			t.Fatal(shift)
		}
	}
}
