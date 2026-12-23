package main

import (
	"encoding/binary"
	"errors"
	"math"
	"time"
)

// What the agent knows of V8's memory, in Node 20 to 26.

const (
	v8Page      = 1 << 18
	inlineNames = 75 // from so many variables on, their names are in a hash table
	intCache    = 6 * 1024
	uuidBatch   = 128
	uuidCache   = 16 * uuidBatch
)

// isSmi is whether a word is a small integer from 0 to most; its value is in the upper half.
func isSmi(w, most uint64) bool { return uint32(w) == 0 && w>>32 <= most }

func smi(n uint64) uint64 { return n << 32 }

// isTagged is whether a word points to an object, which begins one byte before.
func isTagged(w uint64) bool { return w&3 == 1 }

// text is a string of V8's with a byte for each character, as names are.
func (p *process) text(object uint64) string {
	w, err := p.words(object, 2)
	if err != nil || !isTagged(w[0]) || w[1]>>32 > 100 {
		return ""
	}
	b, err := p.read(object+16, int(w[1]>>32))
	if err != nil {
		return ""
	}
	return string(b)
}

// variables finds the context that the variable at `at` is in, if `name` is its
// name there, and answers where each variable of it is. A context is a map, a
// length, a description of the scope, the context around it, for some scopes an
// extension, then the variables. The description has their names.
func (p *process) variables(at uint64, name string) map[string]uint64 {
	from := max(at&^(v8Page-1), at-min(at, 512*8))
	before, err := p.words(from, int(at-from)/8)
	if err != nil {
		return nil
	}
	for i := len(before) - 4; i >= 0; i-- {
		w, head := before[i:], from+uint64(i)*8
		slot := (at-head)/8 - 2
		if !isTagged(w[0]) || !isSmi(w[1], 4096) || w[1]>>32 <= slot || !isTagged(w[2]) || !isTagged(w[3]) {
			continue
		}
		names := p.names(w[2]-1, w[1]>>32)
		for _, first := range []uint64{2, 3} { // without and with an extension
			if object := names[slot-first]; object == 0 || p.text(object) != name {
				continue
			}
			found := map[string]uint64{}
			for index, object := range names {
				found[p.text(object)] = head + (2+first+index)*8
			}
			return found
		}
	}
	return nil
}

// names are the names' places in the description of a scope whose context has
// this length, by the variables' numbers.
func (p *process) names(info, length uint64) map[uint64]uint64 {
	w, err := p.words(info, 4)
	if err != nil || !isTagged(w[0]) || !isSmi(w[3], 4096) {
		return nil
	}
	count := w[3] >> 32
	if count == 0 || length < count+2 || length > count+4 {
		return nil
	}
	// Since Node 24 the scope's place in its file comes before the names.
	w, err = p.words(info+4*8, 4+int(min(count, inlineNames)))
	for len(w) > 0 && isSmi(w[0], math.MaxUint32) {
		w = w[1:]
	}
	if err != nil || uint64(len(w)) < min(count, inlineNames) {
		return nil
	}
	names := map[uint64]uint64{}
	if count < inlineNames {
		for i, object := range w[:count] {
			if !isTagged(object) {
				return nil
			}
			names[uint64(i)] = object - 1
		}
		return names
	}
	table, err := p.words(w[0]-1, 5) // map, length, how many it has, had, and can have
	if err != nil || !isTagged(table[0]) || !isSmi(table[4], 1<<14) || table[2] != smi(count) || table[1] != smi(3+2*(table[4]>>32)) {
		return nil
	}
	pairs, err := p.words(w[0]-1+5*8, int(table[4]>>32)*2)
	if err != nil {
		return nil
	}
	for i := 0; i < len(pairs); i += 2 {
		if isTagged(pairs[i]) && isSmi(pairs[i+1], count-1) {
			names[pairs[i+1]>>32] = pairs[i] - 1
		}
	}
	return names
}

// typedArray is where the bytes of the Uint8Array of this length are that the
// variable at `variable` holds, or 0 when it holds something else.
func (p *process) typedArray(variable, length uint64) uint64 {
	held, err := p.words(variable, 1)
	if err != nil || !isTagged(held[0]) {
		return 0
	}
	w, err := p.words(held[0]-1, 12)
	if err != nil || !isTagged(w[0]) {
		return 0
	}
	for i := 4; i <= 7; i++ { // byte_length, in Node 20 and 22 a word of flags, length, external_pointer, base_pointer
		for _, next := range []int{i + 1, i + 2} {
			if w[i] == length && w[next] == length && w[next+2] == 0 && p.writable.has(w[next+1]) && p.writable.has(w[next+1]+length-1) {
				return w[next+1]
			}
		}
	}
	return 0
}

// isTrue is whether a variable holds `true`: an object whose number is 1.
func (p *process) isTrue(variable uint64) bool {
	held, err := p.words(variable, 1)
	if err != nil || !isTagged(held[0]) {
		return false
	}
	w, err := p.words(held[0]-1, 4)
	return err == nil && w[1] == math.Float64bits(1) && w[3] == smi(1)
}

// Node's lib/internal/crypto/random.js keeps random bytes ready, 6 KiB for
// randomInt() and 128 UUIDs for randomUUID(), and says in two variables how much
// of them is used. When one says that all is, Node takes new ones by itself.
// nodeCaches finds both from the variable that holds the first cache, which is
// there as soon as the module is.
func (p *process) nodeCaches(at uint64) ([]target, error) {
	v := p.variables(at, "randomCache")
	if v == nil {
		return nil, nil
	}
	value := func(name string) uint64 {
		w, err := p.words(v[name], 1)
		if v[name] == 0 || err != nil {
			return math.MaxUint64
		}
		return w[0]
	}
	ints := target{kind: kindInt, pid: p.pid, at: v["randomCacheOffset"], of: p.typedArray(at, intCache), state: at, spent: smi(intCache)}
	if ints.of == 0 {
		return nil, nil // the module of a thread that has ended, whose bytes are gone
	}
	uuids := target{kind: kindUUID, pid: p.pid, at: v["uuidBatch"], of: ints.of, state: at, spent: 0}
	filling := value("asyncCacheFillInProgress")
	if !isSmi(value("randomCacheOffset"), intCache) || !isTagged(filling) || value("kBatchSize") != smi(uuidBatch) || !isSmi(value("uuidBatch"), uuidBatch-1) {
		return []target{ints}, errors.New("Node's crypto module is not as the agent knows it")
	}
	// The variables are not enough when a thread was stopped between reading and
	// writing one, or when new bytes are ready and nobody took note of it yet.
	if p.busy || p.isTrue(v["asyncCacheFillInProgress"]) {
		ints.arrays = append(ints.arrays, at)
		if second := v["asyncRandomCache"]; second != 0 { // since Node 26
			ints.arrays = append(ints.arrays, second)
		}
		uuids.arrays = append(uuids.arrays, v["uuidData"])
	}
	return []target{ints, uuids}, nil
}

// random is whether bytes are without any order: in other data some values are
// much more common than others.
func random(b []byte) bool {
	var count [256]float64
	for _, v := range b {
		count[v]++
	}
	expected, chi := float64(len(b))/256, 0.0
	for _, n := range count {
		chi += (n - expected) * (n - expected) / expected
	}
	return chi < 255+6*math.Sqrt(2*255)
}

// isDoubles is whether this is the length and the content of a FixedDoubleArray
// of 64 numbers that Math.random could give, or the zeros that are there until
// it is used.
func isDoubles(w []uint64) bool {
	if w[0] != smi(64) || len(w) < 65 {
		return false
	}
	for _, v := range w[1:65] {
		if f := math.Float64frombits(v); !(f >= 0 && f < 1) {
			return false
		}
	}
	return true
}

// step is V8's xorshift128+: base/utils/random-number-generator.h.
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
	bits52 form = iota + 1 // until Node 22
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

// provesV8 is whether the state and the store are one generator's.
func (p *process) provesV8(t target) (f form, making bool) {
	state, err := p.words(t.state-8, 3)
	if err != nil || state[0] != smi(16) { // a ByteArray of 16
		return 0, false
	}
	store, err := p.words(t.at, 64)
	if err != nil {
		return 0, false
	}
	return follows(state[1], state[2], store)
}

// follows runs a generator back from its state through the whole store. It
// answers the form that gives every number there, or 0 when none does. V8
// writes the state last: when it is making the next numbers, the first of the
// store follow from the state and only the rest lead to it. Before the first
// use all of it is zero, which is a generator like any other.
func follows(state0, state1 uint64, store []uint64) (f form, making bool) {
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
// base::RandomNumberGenerator that is made with the isolate: a seed, and the
// state that follows from it. A copy has that too.
func seedState(seed uint64) (s0, s1 uint64) {
	mix := func(h uint64) uint64 { // MurmurHash3
		h = (h ^ h>>33) * 0xFF51AFD7ED558CCD
		h = (h ^ h>>33) * 0xC4CEB9FE1A85EC53
		return h ^ h>>33
	}
	s0 = mix(seed)
	return s0, mix(^s0)
}

// seeded is whether three words are such a generator, at most so many steps on.
func seeded(w []uint64, steps int) bool {
	if w[1]>>48 == 0 || w[2]>>48 == 0 { // a pointer, or a small number
		return false
	}
	s0, s1 := seedState(w[0])
	for range steps {
		if s0 == w[1] && s1 == w[2] {
			return true
		}
		s0, s1 = step(s0, s1)
	}
	return false
}

// isolateGenerators finds that generator in every isolate that has one of the
// pages: a page names its heap, which is a part of the isolate, which points to
// the generator. The numbers prove one of them. Every other one is as far from
// its heap, and none is there when the isolate has ended.
func (p *process) isolateGenerators(pages map[uint64]bool) (found []target) {
	heaps := map[[3]uint64]bool{}
	for page := range pages {
		head, _ := p.words(page, 4)
		about, _ := p.words(head[1], 9)
		heaps[[3]uint64{head[2], head[3], about[8]}] = true // in Node 20, in 22, and since 24
	}
	which, distance := -1, uint64(0)
	for _, steps := range []int{1 << 14, 1 << 24} { // the latter takes 40 ms or so
		give := time.Now().Add(200 * time.Millisecond)
		for heap := range heaps {
			for i, at := range heap {
				if which >= 0 || at&7 != 0 || !p.writable.has(at) {
					continue
				}
				isolate, _ := p.words(at, 64<<10/8)
				for j, held := range isolate {
					if held == 0 || held&7 != 0 || !p.writable.has(held) || time.Now().After(give) {
						continue
					}
					if w, err := p.words(held, 3); err == nil && seeded(w, steps) {
						which, distance = i, uint64(j)*8
						break
					}
				}
			}
		}
	}
	if which < 0 {
		return nil
	}
	known := map[uint64]bool{}
	for heap := range heaps {
		place := heap[which] + distance
		held, err := p.words(place, 1)
		if err != nil || held[0] == 0 || held[0]&7 != 0 || !p.writable.has(held[0]) || known[held[0]] {
			continue
		}
		known[held[0]] = true
		found = append(found, target{kind: kindSeed, pid: p.pid, at: held[0], of: held[0], state: place})
	}
	return found
}
