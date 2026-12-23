package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"math"
	"sync"
	"time"
)

const (
	kindOpenSSL = "openssl"
	kindUUID    = "node-uuid"
	kindInt     = "node-random-int"
	kindV8      = "v8-math"
	kindPython  = "python-random"
)

// target is one generator in one process. A snapshot keeps its address.
type target struct {
	kind  string
	pid   int
	at    uint64 // what is written
	state uint64 // v8: the generator's two words; node: the variable that holds the array
	shift uint8  // v8: how a double is made of a word
}

var errChanged = errors.New("it is not what was found there")

func fresh(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

// scan finds every generator the agent knows, each by facts that hold only for it.
func (p *process) scan(deadline time.Time) ([]target, uint64, error) {
	var mu sync.Mutex
	var found []target
	caches, arrays := map[uint64]bool{}, map[uint64]bool{}
	known := map[uint64]bool{}
	add := func(t target) { // once, however many old copies of a variable still lie about
		mu.Lock()
		if !known[t.at] {
			known[t.at] = true
			found = append(found, t)
		}
		mu.Unlock()
	}
	read, err := p.each(deadline, func(b block) {
		for i := 0; i < b.fresh; i++ {
			at := b.at + uint64(i)*8
			switch w := b.words[i:]; {
			case w[0] == 0:
			case p.isDRBG(w) && p.drbgCode(at):
				add(target{kind: kindOpenSSL, pid: p.pid, at: at})
			case w[0] == intCache && len(w) > 2 && (w[1] == intCache || w[2] == intCache):
				mu.Lock()
				for _, back := range []uint64{40, 48, 56} { // the object the length is in; one of them is its start
					arrays[at-back] = true
				}
				mu.Unlock()
			case isDoubles(w):
				mu.Lock()
				caches[at-8] = true
				mu.Unlock()
			case p.isPythonRandom(w):
				add(target{kind: kindPython, pid: p.pid, at: at + 16})
			}
		}
	})
	if err != nil || len(caches)+len(arrays) == 0 {
		return found, read, err
	}
	// V8 leaves old copies of moved variables behind. A copy that is out of date
	// is no reason for doubt when another, of the same module, leads to the UUIDs.
	doubts, proven := map[uint64]error{}, map[uint64]bool{}
	again, err := p.each(deadline, func(b block) {
		for i := 0; i < b.fresh; i++ {
			// A context holds, one after another, the index, the state and the store.
			w := b.words[i:]
			if len(w) < 4 {
				break
			}
			if arrays[w[0]-1] && isSmi(w[1], intCache) && w[2]&3 == 1 && w[3]&3 == 1 {
				found, err := p.nodeCaches(b.at + uint64(i)*8)
				mu.Lock()
				switch {
				case err != nil:
					doubts[found[0].at] = err
				case len(found) == 2:
					proven[found[0].at] = true
				}
				mu.Unlock()
				for _, t := range found {
					add(t)
				}
				continue
			}
			if w[2]&3 != 1 || w[1]&3 != 1 || !isSmi(w[0], 64) || !caches[w[2]-1] {
				continue
			}
			t := target{kind: kindV8, pid: p.pid, at: w[2] - 1 + 16, state: w[1] - 1 + 16}
			if t.shift = p.provesV8(t); t.shift != 0 {
				add(t)
			}
		}
	})
	for module, doubt := range doubts {
		if !proven[module] {
			p.doubts = append(p.doubts, doubt)
		}
	}
	return found, read + again, err
}

// OpenSSL 3.0 to 3.5: struct prov_drbg_st, providers/implementations/rands/drbg_local.h,
// from fork_id on. fork_id is the program's own pid; max_request is two words further.
func (p *process) isDRBG(w []uint64) bool {
	if len(w) < 16 || w[2] != 1<<16 || uint32(w[0]) != p.inside {
		return false
	}
	strength := uint32(w[1])
	return (strength == 128 || strength == 192 || strength == 256) &&
		w[9]>>32 <= 1<<24 && // reseed_interval
		w[10] > 1e9 && w[10] < 1<<33 && // reseed_time
		w[11] <= 1<<20 && // reseed_time_interval
		uint32(w[15]) <= 2 // state
}

// drbgCode proves a DRBG by its four functions, which must lie in a file's code.
// Before 3.4 the struct has one more pointer between them and fork_id.
func (p *process) drbgCode(forkIDAt uint64) bool {
	for _, back := range []uint64{112, 120} {
		f, err := p.words(forkIDAt-back+16, 4)
		if err == nil && p.code.has(f[0]) && p.code.has(f[1]) && p.code.has(f[2]) && p.code.has(f[3]) {
			return true
		}
	}
	return false
}

// Node's lib/internal/crypto/random.js keeps random bytes ready: 6 KiB for
// randomInt() and 128 UUIDs for randomUUID(). Its variables lie one after
// another, in the order they are declared, in Node 20 to 24:
//
//	randomCache, randomCacheOffset, asyncCacheFillInProgress, asyncCachePendingTasks
//	kBatchSize, uuidData, uuidNotBuffered, uuidBatch
const (
	intCache  = 6 * 1024
	uuidBatch = 128
	uuidCache = 16 * uuidBatch
)

// isSmi is whether a word of V8's is a small integer from 0 to most.
func isSmi(w, most uint64) bool { return uint32(w) == 0 && w>>32 <= most }

// typedArray is where the bytes of the Uint8Array of this length are that the
// variable at `variable` holds, or 0 when it holds something else.
func (p *process) typedArray(variable, length uint64) uint64 {
	held, err := p.words(variable, 1)
	if err != nil || held[0]&3 != 1 {
		return 0
	}
	w, err := p.words(held[0]-1, 12)
	if err != nil {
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

// nodeCaches finds both caches from the variable that holds the first. That one
// is there as soon as the module is loaded, so that a UUID cache which is not
// where it should be is noticed.
func (p *process) nodeCaches(variable uint64) (found []target, err error) {
	at := p.typedArray(variable, intCache)
	if at == 0 {
		return nil, nil
	}
	found = append(found, target{kind: kindInt, pid: p.pid, at: at, state: variable})
	const far = 128
	w, err := p.words(variable, far)
	if err != nil {
		return found, err
	}
	for i := 4; i+3 < far; i++ {
		if w[i] != uuidBatch<<32 || !isSmi(w[i+3], uuidBatch-1) {
			continue
		}
		holder := variable + uint64(i+1)*8
		if at := p.typedArray(holder, uuidCache); at != 0 {
			return append(found, target{kind: kindUUID, pid: p.pid, at: at, state: holder}), nil
		}
		if w[i+1] == w[i+2] && isSmi(w[i+3], 0) { // both undefined: no UUID was made yet
			return found, nil
		}
	}
	return found, errors.New("Node's ready UUIDs are not where the agent knows them")
}

// V8: FixedDoubleArray(64) with numbers that Math.random() could give.
func isDoubles(w []uint64) bool {
	if w[0] != 64<<32 || len(w) < 65 {
		return false
	}
	for _, v := range w[1:65] {
		if f := math.Float64frombits(v); !(f >= 0 && f < 1) {
			return false
		}
	}
	return w[1] != w[2]
}

// CPython: random.Random is an object head, an index and 624 words.
func (p *process) isPythonRandom(w []uint64) bool {
	if len(w) < 315 || w[0] >= 1<<32 || uint32(w[2]) < 1 || uint32(w[2]) > 624 || !p.writable.has(w[1]) {
		return false
	}
	pointer, err := p.words(w[1]+24, 1)
	if err != nil {
		return false
	}
	name, _ := p.read(pointer[0], 24)
	name, _, _ = bytes.Cut(name, []byte{0})
	if n := string(name); n != "Random" && n != "random.Random" && n != "_random.Random" {
		return false
	}
	seen := map[uint64]bool{}
	for _, v := range w[3:314] {
		seen[v] = true
	}
	return len(seen) > 300
}

// V8's xorshift128+: base/utils/random-number-generator.h.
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

// double makes a number of a word as V8 does: from 52 bits until Node 22, from 53 since.
func double(word uint64, shift uint8) uint64 {
	if shift == 12 {
		return math.Float64bits(math.Float64frombits(word>>12|0x3FF<<52) - 1)
	}
	return math.Float64bits(float64(word>>11) / (1 << 53))
}

// provesV8 runs the generator back from its state through the whole store. It
// answers the shift that gives every number there, or 0 when none does.
func (p *process) provesV8(t target) uint8 {
	state, err := p.words(t.state, 2)
	if err != nil {
		return 0
	}
	store, err := p.words(t.at, 64)
	if err != nil {
		return 0
	}
next:
	for _, shift := range []uint8{12, 11} {
		s0, s1 := state[0], state[1]
		for i := 63; i >= 0; i-- {
			if double(s0, shift) != store[i] {
				continue next
			}
			s0, s1 = unstep(s0, s1), s0
		}
		return shift
	}
	return 0
}

// repair gives a generator fresh state, once it is again proven to be there.
func (p *process) repair(t target) error {
	write := func(at uint64, b []byte) error {
		if _, err := p.mem.WriteAt(b, int64(at)); err != nil {
			return err
		}
		got, err := p.read(at, len(b))
		if err == nil && !bytes.Equal(got, b) {
			err = errors.New("it does not read back as written")
		}
		return err
	}
	switch t.kind {
	case kindOpenSSL:
		// OpenSSL reseeds by itself, in its own locks, when fork_id is not getpid().
		w, err := p.words(t.at, 16)
		if err != nil || !p.isDRBG(w) || !p.drbgCode(t.at) {
			return errChanged
		}
		return write(t.at, make([]byte, 4))
	case kindUUID, kindInt:
		length := uint64(uuidCache)
		if t.kind == kindInt {
			length = intCache
		}
		if p.typedArray(t.state, length) != t.at {
			return errChanged
		}
		return write(t.at, fresh(int(length)))
	case kindV8:
		if p.provesV8(t) != t.shift {
			return errChanged
		}
		seed := fresh(16)
		s0, s1 := binary.LittleEndian.Uint64(seed), binary.LittleEndian.Uint64(seed[8:])
		var store []byte
		for range 64 {
			s0, s1 = step(s0, s1)
			store = binary.LittleEndian.AppendUint64(store, double(s0, t.shift))
		}
		if err := write(t.at, store); err != nil {
			return err
		}
		return write(t.state, binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, s0), s1))
	case kindPython:
		w, err := p.words(t.at-16, 315)
		if err != nil || !p.isPythonRandom(w) {
			return errChanged
		}
		return write(t.at, append([]byte{0x70, 2, 0, 0}, fresh(624*4)...)) // index 624: make new numbers first
	}
	return errors.New("not a kind of generator")
}
