package main

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"slices"
)

// A Mersenne Twister is a table of random words, and how many of them are given out.
// C++ has it as std::mt19937 and std::mt19937_64, Ruby as Random, PHP as mt_rand, and
// numpy as numpy.random. After the last word it makes the whole table anew, each word
// of itself, the next, and one further on. The very last is made of the first, which
// is new by then, of another new one, and of the top of what it was before. That top
// is all that is not in the table any more, so 31 bits of the last word must be right.
const kindTwister = "mersenne-twister"

// twister is one of its kinds, and how its table lies in memory.
type twister struct {
	n, further int    // how many words, and how far on the third is
	bits, room int    // how many a word has, and how many bytes it takes
	matrix     uint64 // what is added when the next word is odd
	lost       uint64 // the bits that came from the top of what was there
	seed       uint64 // each word of a new table is the one before times this
}

const lowBits = 1<<31 - 1 // what is taken of the next word

var (
	twister32 = twister{624, 397, 32, 4, 0x9908B0DF, 1 << 30, 1812433253}
	twister64 = twister{312, 156, 64, 8, 0xB5026F5AA96619E9, (1<<33 - 1) << 30, 6364136223846793005}
	// With glibc the type that C++ takes for 32 bits has 64.
	twisterC = twister{624, 397, 32, 8, 0x9908B0DF, 1 << 30, 1812433253}
)

func (t twister) length() int { return t.n * t.room / 8 }

func (t twister) word(w []uint64, i int) uint64 {
	if t.room == 4 {
		return w[i/2] >> (i % 2 * 32) & 0xFFFFFFFF
	}
	return w[i]
}

// turned is what a word gives to the one before it.
func (t twister) turned(y uint64) uint64 { return y>>1 ^ y&1*t.matrix }

// made is whether a word was made of the others as they are, when it was the last.
func (t twister) made(w []uint64, i int) bool {
	y := t.word(w, (i+1)%t.n) & lowBits
	return (t.word(w, i)^t.word(w, (i+t.further)%t.n)^t.turned(y))&^t.lost == 0
}

// seeded is whether the table is as a seed makes it, and nothing was given out yet.
func (t twister) seeded(w []uint64) bool {
	if t.bits == 32 && t.word(w, 0) == 1<<31 {
		return t.seededByMany(w)
	}
	for _, i := range []int{1, 2, 3, t.n - 1} {
		before := t.word(w, i-1)
		if next := t.seed*(before^before>>(t.bits-2)) + uint64(i); (t.word(w, i)^next)<<(64-t.bits) != 0 {
			return false
		}
	}
	return true
}

// seededByMany is whether the table is as several numbers make it: Ruby's seeds, and
// lists for numpy. Each is added in turn to a word of the table that one seed always
// makes. So what was added must come again and again.
func (t twister) seededByMany(w []uint64) bool {
	x, always := make([]uint32, t.n), make([]uint32, t.n)
	always[0] = 19650218
	for i := range t.n {
		x[i] = uint32(t.word(w, i))
		if i > 0 {
			always[i] = 1812433253*(always[i-1]^always[i-1]>>30) + uint32(i)
		}
	}
	last := x[t.n-1]
	x[1] = x[1] + 1 ^ (last^last>>30)*1566083941
	for i := t.n - 1; i > 1; i-- {
		x[i] = x[i] + uint32(i) ^ (x[i-1]^x[i-1]>>30)*1566083941
	}
	added := make([]uint32, t.n-3) // to the words from the fourth on
	for i := range added {
		added[i] = x[i+3] - (always[i+3] ^ (x[i+2]^x[i+2]>>30)*1664525)
	}
	for many := 1; many <= t.n/2; many++ {
		if slices.Equal(added[many:], added[:len(added)-many]) {
			return true
		}
	}
	return false
}

// varied is whether the table can be random at all: no two words alike, none small.
func (t twister) varied(w []uint64) bool {
	seen, small := map[uint64]bool{}, 0
	for i := range t.n {
		v := t.word(w, i)
		if v>>32 != 0 && t.bits == 32 {
			return false
		}
		if v>>(t.bits-12) == 0 {
			small++
		}
		if small > 8 || i == 32 && len(seen) < 31 {
			return false
		}
		seen[v] = true
	}
	return len(seen) > t.n-4 && t.free(w, 0, t.n/2) && t.free(w, t.n/2, t.n)
}

// isTable is whether that can be all of a table that is still used. Where one was given
// up, what came later may have taken a part of it: a number, or where something is. In
// a table those come by chance once in millions, but for its first word, which may be a
// seed. Where each number has room for two, only 0 is so rare.
func (p *process) isTable(t twister, w []uint64) bool {
	for _, v := range w[1:t.length()] {
		if v == 0 || t.room*8 == t.bits && (v < 1<<32 || p.writable.has(v) || p.code.has(v)) {
			return false
		}
	}
	return t.varied(w)
}

// free is whether no bit of these words follows from the others of it: then as many
// words as it has bits are such that none is what some others make when they are added
// without a carry. Of random words that is always so. Of addresses and what is made of
// them it is not, for most of their bits are the same. Chromium has lists of free
// memory, an address and its opposite in turn, whose last word would be right.
func (t twister) free(w []uint64, from, to int) bool {
	var by [64]uint64
	free := 0
	for i := from; i < to && free < t.bits; i++ {
		for v := t.word(w, i); v != 0; {
			high := bits.Len64(v) - 1
			if by[high] == 0 {
				by[high] = v
				free++
				break
			}
			v ^= by[high]
		}
	}
	return free == t.bits
}

// beginsAnew is whether some word of a table was just made, and those after it not yet.
func (t twister) beginsAnew(w []uint64) bool {
	for k := range t.n - 1 {
		if t.made(w, k) {
			return true
		}
	}
	return false
}

// twisterAt is the one that has in this word how many of its table are given out or
// left, or whether one there was making its table anew.
func (p *process) twisterAt(w []uint64, i int, at uint64) (t target, ok, making bool) {
	given, more := w[i]&0xFFFFFFFF, w[i]>>32
	if given > 624 || more > 1 {
		return
	}
	is := func(kind twister, from int) target {
		start := at - uint64(i-from)*8
		return target{kind: kindTwister, pid: p.pid, at: start, of: start, twister: kind, old: bytesOf(w[from : from+kind.length()]),
			bytes: []span{{start, start + uint64(kind.length())*8}}}
	}
	// Ruby, and PHP until 8.1, have before it where in the table the next word is. While
	// they make a new table that may still be its end, or be its beginning already. Other
	// pointers near a table can fit as well, so the table itself must be right too.
	for _, from := range []int{i - 313, i - 314} {
		if from < 0 {
			break
		}
		start := at - uint64(i-from)*8
		next, table := w[i-1]-start, w[from:from+twister32.length()]
		if fits := next == (624-given)*4 || next == (625-given)*4 || given%624 == 0 && (next == 0 || next == 624*4); !fits || !p.isTable(twister32, table) {
			continue
		}
		if twister32.made(table, 623) || twister32.seeded(table) {
			return is(twister32, from), true, false
		}
		if twister32.beginsAnew(table) {
			return t, false, true
		}
	}
	if more != 0 || given == 0 {
		return
	}
	try := func(kind twister, from int) bool {
		if from < 0 || from+kind.length() > len(w) || int(given) > kind.n {
			return false
		}
		table := w[from : from+kind.length()]
		// The first table of numpy's of now is the kernel's randomness, but for its first
		// word, and the one number that it gives of that is its last.
		first := len(p.numpy) > 0 && given == 623 && kind == twister32 && kind.word(table, 0) == 1<<31
		if last := first || kind.made(table, kind.n-1); !last && int(given) < kind.n || !p.isTable(kind, table) {
			return false
		} else if last || kind.seeded(table) {
			t, ok = is(kind, from), true
			return true
		}
		if kind.room*8 == kind.bits && table[len(table)-1]>>48 == 0 {
			return false // it ends with a pointer, as if it began too late
		}
		making = kind.beginsAnew(table)
		return making
	}
	// C++ and numpy have the number behind the table, PHP since 8.2 before it.
	if i > 0 && w[i-1] != 0 && (try(twister64, i-312) || try(twister32, i-312) || try(twisterC, i-624)) {
		return
	}
	try(twister32, i+1)
	return
}

// freshTwister is another table, which makes the same sense as that which was there.
// It is right at any moment when no thread is making it anew.
func (p *process) freshTwister(t target) ([]byte, error) {
	if old, err := p.read(t.at, len(t.old)); err != nil || !bytes.Equal(old, t.old) {
		return nil, errChanged
	}
	kind, b := t.twister, fresh(len(t.old))
	put := func(i int, v uint64) {
		if kind.room == 4 {
			binary.LittleEndian.PutUint32(b[4*i:], uint32(v))
		} else {
			binary.LittleEndian.PutUint64(b[8*i:], v)
		}
	}
	get := func(i int) uint64 {
		if kind.room == 4 {
			return uint64(binary.LittleEndian.Uint32(b[4*i:]))
		}
		return binary.LittleEndian.Uint64(b[8*i:]) << (64 - kind.bits) >> (64 - kind.bits)
	}
	for i := range kind.n {
		put(i, get(i))
	}
	top := get(kind.n-1) &^ lowBits
	put(kind.n-1, get(kind.further-1)^kind.turned(top|get(0)&lowBits))
	return b, nil
}

// isTwister is whether a file has the numbers of one in its code.
func isTwister(whole []byte) bool {
	return slices.ContainsFunc(twisters, func(numbers []uint32) bool {
		return !slices.ContainsFunc(numbers, func(n uint32) bool { return !bytes.Contains(whole, binary.LittleEndian.AppendUint32(nil, n)) })
	})
}
