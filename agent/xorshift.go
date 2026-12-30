package main

import (
	"encoding/binary"
	"math"
	"sync"
)

// V8's random numbers: xorshift128+, from its base/utils/random-number-generator.h.

func step(s0, s1 uint64) (uint64, uint64) {
	a := s0 ^ s0<<23
	a ^= a >> 17
	a ^= s1 ^ s1>>26
	return s1, a
}

// unstep is the first word before a step.
func unstep(s0, s1 uint64) uint64 {
	mixed := s1 ^ s0 ^ s0>>26
	a := mixed
	for range 4 {
		a = mixed ^ a>>17
	}
	b := a
	for range 3 {
		b = a ^ b<<23
	}
	return b
}

// form is how V8 makes a number of the state.
type form uint8

const (
	unused form = iota + 1 // no number yet: V8 seeds the state when it needs the first
	bits52                 // until Node 22
	bits53                 // Node 24
	sum53                  // Node 26: xorshift128+ as it was meant, with its sum
)

func number(s0, s1 uint64, f form) uint64 {
	switch f {
	case bits52:
		return math.Float64bits(math.Float64frombits(s0>>12|0x3FF<<52) - 1)
	case bits53:
		s1 = 0
	}
	return math.Float64bits(float64((s0+s1)>>11) / (1 << 53))
}

// follows runs a generator back from its state through the whole store. It
// answers the form that gives every number there, or 0 when none does. V8
// writes the state last: when it is making the next numbers, the first of the
// store follow from the state and only the rest lead to it.
func follows(state0, state1 uint64, store []uint64) (f form, making bool) {
	if state0|state1 == 0 {
		return unused, false
	}
next:
	for _, f := range []form{bits52, bits53, sum53} {
		s0, s1, last := state0, state1, len(store)-1
		for ; last >= 0 && number(s0, s1, f) == store[last]; last-- {
			s0, s1 = unstep(s0, s1), s0
		}
		s0, s1 = state0, state1
		for i := 0; i <= last; i++ {
			if s0, s1 = step(s0, s1); number(s0, s1, f) != store[i] {
				continue next
			}
		}
		return f, last >= 0
	}
	return 0, false
}

// numbers is a store of fresh numbers and the state they end in.
func numbers(f form) (store, state []byte) {
	seed := fresh(16)
	s0, s1 := binary.LittleEndian.Uint64(seed), binary.LittleEndian.Uint64(seed[8:])
	for range 64 {
		s0, s1 = step(s0, s1)
		store = binary.LittleEndian.AppendUint64(store, number(s0, s1, f))
	}
	return store, binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, s0), s1)
}

// V8 seeds Math.random, in each context when it is first used there, from one
// base::RandomNumberGenerator that every isolate has: a seed, and the state that
// follows from it. A copy has that too.
func seedState(seed uint64) (s0, s1 uint64) {
	s0 = mix(seed)
	return s0, mix(^s0)
}

func mix(h uint64) uint64 { // MurmurHash3
	h = (h ^ h>>33) * 0xFF51AFD7ED558CCD
	h = (h ^ h>>33) * 0xC4CEB9FE1A85EC53
	return h ^ h>>33
}

// unmix is what mix makes this of.
func unmix(h uint64) uint64 {
	h = (h ^ h>>33) * inverse(0xC4CEB9FE1A85EC53)
	h = (h ^ h>>33) * inverse(0xFF51AFD7ED558CCD)
	return h ^ h>>33
}

// maySeed is whether three words look like such a generator: the last two are
// neither pointers nor small numbers. One in 2^15 has a small one all the same.
func maySeed(w []uint64) bool { return w[1]>>48 != 0 && w[2]>>48 != 0 }

// seeds is whether they are one: the state comes after the seed's, in 2^14 steps
// or, for an old one, in 2^36. That both of its words are small never happens.
func seeds(w []uint64, old bool) bool {
	if (w[1]|w[2])>>48 == 0 {
		return false
	}
	s0, s1 := seedState(w[0])
	for range 1 << 14 {
		if s0 == w[1] && s1 == w[2] {
			return true
		}
		s0, s1 = step(s0, s1)
	}
	return old && comes([2]uint64{w[1], w[2]}, [2]uint64{s0, s1})
}

// comes is whether a state comes after another. The next 2^18 states after the
// one are noted, and from the other it goes on 2^18 steps at once, so that it
// must meet one of them if there are at most 2^36 between the two.
func comes(after, before [2]uint64) bool {
	near := make(map[[2]uint64]bool, 1<<18)
	for range 1 << 18 {
		near[after] = true
		after[0], after[1] = step(after[0], after[1])
	}
	for range 1 << 18 {
		if near[before] {
			return true
		}
		before = far().of(before)
	}
	return near[before]
}

// leap is many steps at once. A step only shifts and xors: what it makes of a
// state is the xor of what it makes of each of its bits, and so are any number
// of steps. This is what they make of every byte in each of its 16 places.
type leap [16][256][2]uint64

func (l *leap) of(s [2]uint64) (to [2]uint64) {
	for i := range 16 {
		from := &l[i][byte(s[i/8]>>(i%8*8))]
		to[0] ^= from[0]
		to[1] ^= from[1]
	}
	return
}

func leaps(once func([2]uint64) [2]uint64) *leap {
	l := new(leap)
	for bit := range 128 {
		var s [2]uint64
		s[bit/64] = 1 << (bit % 64)
		s = once(s)
		for b := range 256 {
			if b>>(bit%8)&1 == 1 {
				l[bit/8][b][0] ^= s[0]
				l[bit/8][b][1] ^= s[1]
			}
		}
	}
	return l
}

var far = sync.OnceValue(func() *leap { // 2^18 steps
	l := leaps(func(s [2]uint64) [2]uint64 { s[0], s[1] = step(s[0], s[1]); return s })
	for range 18 {
		half := l
		l = leaps(func(s [2]uint64) [2]uint64 { return half.of(half.of(s)) })
	}
	return l
})
