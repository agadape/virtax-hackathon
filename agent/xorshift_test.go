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

func TestNumberIsBelowOne(t *testing.T) {
	for _, f := range []form{bits52, bits53, sum53} {
		if n := math.Float64frombits(number(math.MaxUint64, 0, f)); !(n < 1) {
			t.Fatal(f, n)
		}
		if number(0, 0, f) != 0 {
			t.Fatal(f)
		}
	}
}

// V8's MathRandom::RefillCache, stopped after it wrote so many numbers.
func refill(s0, s1 uint64, store []uint64, f form, stop int) (uint64, uint64) {
	n0, n1 := s0, s1
	for i := range min(stop, len(store)) {
		n0, n1 = step(n0, n1)
		store[i] = number(n0, n1, f)
	}
	if stop < len(store)+1 {
		return s0, s1 // the state is written last
	}
	return n0, n1
}

func TestFollows(t *testing.T) {
	for _, f := range []form{bits52, bits53, sum53} {
		store := make([]uint64, 64)
		if f, making := follows(0, 0, store); f != unused || making {
			t.Fatal("an unused generator is not making numbers")
		}
		s0, s1 := refill(3<<50+7, 5<<60+1, store, f, 65)
		if got, making := follows(s0, s1, store); got != f || making {
			t.Fatal(f, got, making)
		}
		for stop := 1; stop <= 64; stop++ {
			half := append([]uint64(nil), store...)
			h0, h1 := refill(s0, s1, half, f, stop)
			if got, making := follows(h0, h1, half); got != f || !making {
				t.Fatal(f, stop, got, making)
			}
			half[stop/2]++
			if got, _ := follows(h0, h1, half); got != 0 {
				t.Fatal("a store that is not the generator's was taken for it")
			}
		}
	}
}

// after is what a generator with this seed is after so many leaps and steps.
func after(seed uint64, leaps, steps int) []uint64 {
	s0, s1 := seedState(seed)
	s := [2]uint64{s0, s1}
	for range leaps {
		s = far().of(s)
	}
	for range steps {
		s[0], s[1] = step(s[0], s[1])
	}
	return []uint64{seed, s[0], s[1]}
}

func TestLeap(t *testing.T) {
	if a, b := after(7, 3, 5), after(7, 0, 3<<18+5); a[1] != b[1] || a[2] != b[2] {
		t.Fatal("a leap is not as many steps as it should be")
	}
}

// small is a generator of which one word of the state looks like a pointer or a
// small number.
func small(which int) []uint64 {
	for seed := uint64(1); ; seed++ {
		if w := after(seed, 0, 0); w[1+which]>>48 == 0 {
			return w
		}
	}
}

func TestSeeds(t *testing.T) {
	for _, c := range []struct {
		leaps, steps int
		young, old   bool
	}{
		{0, 0, true, true},
		{0, 1000, true, true},
		{0, 1 << 14, false, true},
		{5, 12345, false, true},
		{1<<18 - 1, 77, false, true},
		{1<<18 + 2, 0, false, false}, // too far to be proven
	} {
		w := after(0x0123456789ABCDEF, c.leaps, c.steps)
		if seeds(w, false) != c.young || seeds(w, true) != c.old {
			t.Errorf("after %d leaps and %d steps: %v %v", c.leaps, c.steps, seeds(w, false), seeds(w, true))
		}
		if w[0]++; seeds(w, true) {
			t.Error("the state of another seed is taken for this one's")
		}
	}
	for i := range 2 {
		if w := small(i); w[1+i]>>48 != 0 || !seeds(w, false) || !seeds(w, true) {
			t.Error("a state with a small word is not taken for one", w)
		}
	}
	if seeds([]uint64{1, 0x7F0000001000, 1 << 60}, true) {
		t.Error("a pointer is taken for a state")
	}
}
