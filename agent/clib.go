package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"regexp"
	"slices"
)

// The generators of the C library: random() and rand(), and those named after
// drand48(). A program seeds them once, often with the time, and none of them
// looks whether it was copied. Nobody should take secrets from them. A value that
// a thread has taken when the program is stopped is in every copy, once: it is as
// if it had been made before.
const kindC = "c-random"

var (
	glibc = regexp.MustCompile(`/libc(\.so\.6|-2[\d.]+\.so)$`)
	musl  = regexp.MustCompile(`/(ld-musl-|libc\.musl-)[\w.-]+$`)
)

// cLibrary is where a process has one.
type cLibrary struct {
	glibc        bool
	random, rand span // the functions
	variables    span
}

// lags are how many words back random() adds, by how many it keeps. It keeps 31
// unless a program gives it a place of its own.
var lags = map[uint64]uint64{7: 3, 15: 1, 31: 3, 63: 1}

// unseeded31 is what random() begins with when nobody gave it a seed: that of 1.
var unseeded31 = func() (b []byte) {
	table := [31]uint32{1}
	for i := range 30 {
		table[i+1] = uint32(16807 * uint64(table[i]) % math.MaxInt32)
	}
	for i := range 310 {
		table[(i+3)%31] += table[i%31]
	}
	for _, v := range table {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return
}()

// cRandom finds what the C library's generators keep, once a program has given
// them a seed or used them. It answers also whether it knows them all there. In a
// program that has only just begun the library may not have its data yet, or not know
// where in memory it is: until then nothing can have used it.
func (p *process) cRandom(c cLibrary) (found []target, sure bool) {
	begun := p.writable.has(c.variables.to - 1)
	add := func(at uint64, n int, unused []byte) {
		if old, err := p.read(at, n); err == nil && !bytes.Equal(old, unused) {
			found = append(found, target{kind: kindC, pid: p.pid, at: at, of: at, old: old, bytes: []span{{at, at + uint64(n)}}})
		}
	}
	from := c.variables.from &^ 7
	b, err := p.read(from, int(c.variables.to-from)&^7)
	if err != nil {
		return nil, !begun
	}
	w := make([]uint64, len(b)/8)
	for i := range w {
		w[i] = binary.LittleEndian.Uint64(b[i*8:])
	}
	for i := range w {
		// glibc's struct random_data: where it adds, what it adds, the table, its type
		// and how many words it has, how far apart the first two are, and the table's end.
		if i+5 < len(w) {
			table, words, lag := w[i+2], w[i+3]>>32, w[i+4]<<32>>32
			if lags[words] == lag && lag != 0 && w[i+5] == table+words*4 && p.writable.has(table) &&
				w[i] >= table && w[i] < w[i+5] && w[i+1] >= table && w[i+1] < w[i+5] && (w[i]-table)%4 == 0 && (w[i]-w[i+1]+words*4)%(words*4) == lag*4 {
				unused := unseeded31
				if w[i+1] != table || words != 31 { // it was used
					unused = nil
				}
				add(table, int(words*4), unused)
				sure = true
			} else if words == 31 && lag == 3 && slices.ContainsFunc([]uint64{w[i], w[i+1], table, w[i+5]}, p.nowhere) { // one after the other gets it
				sure = true
			}
		}
		// glibc's struct drand48_data: the state, the one before, what is added, whether
		// there is one, and what it is multiplied with.
		if i+2 < len(w) && w[i+2] == 0x5DEECE66D && w[i+1]>>32 == 1<<16|0xB {
			add(from+uint64(i)*8, 6, nil)
		}
	}
	// musl's __seed48: the state, and those two numbers in parts of 16 bits.
	for i := 6; ; {
		j := bytes.Index(b[min(i, len(b)):], []byte{0x6D, 0xE6, 0xEC, 0xDE, 5, 0, 0xB, 0})
		if j < 0 {
			break
		}
		add(from+uint64(i+j-6), 6, make([]byte, 6))
		i += j + 8
	}
	if !c.glibc {
		sure = p.muslRandom(c, add)
	}
	return found, sure || !begun && len(found) == 0
}

// nowhere is whether this is what a pointer has before its library is told where in
// memory it is: nothing, or how far into the library it points.
func (p *process) nowhere(pointer uint64) bool { return pointer < 1<<24 && !p.writable.has(pointer) }

// muslRandom finds what musl's random() and rand() keep by the variables that
// their code refers to, and answers whether both are as it knows them.
func (p *process) muslRandom(c cLibrary, add func(at uint64, n int, unused []byte)) bool {
	code := func(function span) []byte {
		b, _ := p.read(function.from, int(function.to-function.from))
		return b
	}
	var tables, places []uint64
	full, known := false, false
	for _, at := range refers(code(c.random), c.random.from, c.variables) {
		w, err := p.words(at, 1)
		if err != nil || at%4 != 0 {
			continue
		}
		if at%8 == 0 && w[0]%4 == 0 && p.writable.has(w[0]) {
			tables = append(tables, w[0])
		}
		known = known || at%8 == 0 && !p.nowhere(w[0]) && w[0]>>47 == 0 && w[0]<<32>>32 != 31
		if n := w[0] << 32 >> 32; n < 31 {
			places = append(places, n)
		} else if n == 31 {
			full = true
		}
	}
	if len(tables) == 0 && !known && full && slices.Contains(places, 0) && slices.Contains(places, 3) {
		return true
	}
	// Where it adds and what it adds are three words apart, round the table.
	if len(tables) != 1 || !full || !slices.ContainsFunc(places, func(n uint64) bool { return slices.Contains(places, (n+3)%31) }) {
		return false
	}
	if first, err := p.words(tables[0], 1); err != nil || first[0] != 0xC0B18CCF5851F42D { // with which it begins
		add(tables[0], 31*4, nil)
	}
	// This has the number it multiplies with in its code, and one variable.
	multiplies := code(c.rand)
	seeds := slices.DeleteFunc(refers(multiplies, c.rand.from, c.variables), func(at uint64) bool { return at%8 != 0 })
	if len(seeds) != 1 || !bytes.Contains(multiplies, binary.LittleEndian.AppendUint64(nil, 6364136223846793005)) {
		return false
	}
	add(seeds[0], 8, make([]byte, 8))
	return true
}
