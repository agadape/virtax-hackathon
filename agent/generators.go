package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	kindOpenSSL = "openssl"
	kindUUID    = "node-uuid"
	kindInt     = "node-random-int"
	kindV8      = "v8-math"
	kindSeed    = "v8-seed"
	kindPython  = "python-random"
)

// target is one generator in one process. A snapshot keeps its address.
type target struct {
	kind   string
	pid    int
	at     uint64   // what is written
	of     uint64   // whose it is: V8 leaves old copies of what it moved, and each is written
	state  uint64   // v8-math: the generator's two words; v8-seed: what points to it; node: the first cache's variable
	form   form     // v8-math: how a number is made of the state
	spent  uint64   // node: what says that all of the cache is used
	arrays []uint64 // node: the variables that hold bytes to write too
	was    []uint64 // v8-seed: its numbers, which proved it
}

var errChanged = errors.New("it is not what was found there")

func fresh(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

// The name of the first cache of Node's crypto module, as V8 has it in memory
// once the module is loaded.
var moduleName = [2]uint64{binary.LittleEndian.Uint64([]byte("randomCa")), uint64('c') | uint64('h')<<8 | uint64('e')<<16}

// scan finds every generator the agent knows, each by facts that hold only for it.
func (p *process) scan(deadline time.Time) ([]target, uint64, error) {
	var mu sync.Mutex
	var found []target
	caches, arrays := map[uint64]bool{}, map[uint64]bool{}
	known := map[uint64]bool{}
	pages := map[uint64]bool{}
	module := false
	add := func(t target) {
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
				add(target{kind: kindOpenSSL, pid: p.pid, at: at, of: at})
			case p.bytesOf(w, intCache) != 0:
				mu.Lock()
				for _, back := range []uint64{40, 48, 56} { // the object this is in; one of them is its start
					arrays[at-back] = true
				}
				mu.Unlock()
			case isDoubles(w):
				mu.Lock()
				caches[at-8] = true
				mu.Unlock()
			case len(w) > 3 && w[2] == moduleName[0] && w[3]&0xFFFFFF == moduleName[1] && w[1]>>32 == 11:
				mu.Lock()
				module = true
				mu.Unlock()
			case p.isPythonRandom(w):
				add(target{kind: kindPython, pid: p.pid, at: at + 16, of: at})
			}
		}
	})
	if err != nil || len(caches)+len(arrays) == 0 && !module {
		return found, read, err
	}
	// A copy that is out of date is no reason for doubt when another, of the same
	// module, is as it should be.
	doubts, proven := map[uint64]error{}, map[uint64]bool{}
	again, err := p.each(deadline, func(b block) {
		for i := 0; i < b.fresh; i++ {
			w := b.words[i:]
			if len(w) < 3 {
				break
			}
			if arrays[w[0]-1] && isSmi(w[1], intCache) {
				ready, err := p.nodeCaches(b.at + uint64(i)*8)
				if len(ready) == 0 {
					continue
				}
				mu.Lock()
				if err != nil {
					doubts[ready[0].of] = err
				} else {
					proven[ready[0].of] = true
				}
				mu.Unlock()
				for _, t := range ready {
					if err == nil {
						add(t)
					}
				}
				continue
			}
			// A context of JavaScript's globals holds, one after another, how many
			// numbers are left, the state and the store.
			if !isSmi(w[0], 64) || !isTagged(w[1]) || !isTagged(w[2]) || !caches[w[2]-1] {
				continue
			}
			t := target{kind: kindV8, pid: p.pid, at: w[2] - 1 + 16, of: w[2], state: w[1] - 1 + 16}
			form, making := p.provesV8(t)
			if t.form = form; form > unused && !making {
				add(t)
			}
			mu.Lock()
			p.making = p.making || making
			if form != 0 {
				pages[(b.at+uint64(i)*8)&^(v8Page-1)] = true
			}
			mu.Unlock()
		}
	})
	for of, doubt := range doubts {
		if !proven[of] {
			p.doubts = append(p.doubts, doubt)
		}
	}
	if module && len(proven) == 0 {
		p.doubts = append(p.doubts, errors.New("Node's crypto module is loaded, and not where the agent can find it"))
	}
	if p.javascript = len(pages) > 0; p.javascript {
		seeds, sure := p.isolateGenerators(pages)
		found, p.unseeded = append(found, seeds...), !sure
	}
	return found, read + again, err
}

// OpenSSL 3.0 to 4.1: struct prov_drbg_st of providers/implementations, from
// fork_id on. fork_id is the program's own pid; max_request is two words further.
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
		again, err := p.nodeCaches(t.state)
		if err != nil || !slices.ContainsFunc(again, func(a target) bool { return a.at == t.at && a.of == t.of }) {
			return errChanged
		}
		length := map[string]uint64{kindUUID: uuidCache, kindInt: intCache}[t.kind]
		for _, variable := range t.arrays {
			at := p.typedArray(variable, length)
			if old, err := p.read(at, int(length)); at == 0 || err != nil || !random(old) {
				continue // not used yet, or no longer the module's
			}
			if err := write(at, fresh(int(length))); err != nil {
				return err
			}
		}
		return write(t.at, binary.LittleEndian.AppendUint64(nil, t.spent))
	case kindV8:
		if form, making := p.provesV8(t); form != t.form || making {
			return errChanged
		}
		store, state := numbers(t.form)
		if err := write(t.at, store); err != nil {
			return err
		}
		return write(t.state, state)
	case kindSeed:
		if held, err := p.words(t.state, 1); err != nil || held[0] != t.at {
			return errChanged
		}
		if w, err := p.words(t.at, 3); err != nil || !slices.Equal(w, t.was) {
			return errChanged
		}
		seed := fresh(8)
		s0, s1 := seedState(binary.LittleEndian.Uint64(seed))
		return write(t.at, binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(seed, s0), s1))
	case kindPython:
		w, err := p.words(t.at-16, 315)
		if err != nil || !p.isPythonRandom(w) {
			return errChanged
		}
		return write(t.at, append([]byte{0x70, 2, 0, 0}, fresh(624*4)...)) // index 624: make new numbers first
	}
	return errors.New("not a kind of generator")
}
