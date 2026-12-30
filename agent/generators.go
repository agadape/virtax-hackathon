package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"sync"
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
	kind    string
	pid     int
	at      uint64   // what is written
	of      uint64   // whose it is: V8 leaves old copies of what it moved, and each is written
	state   uint64   // v8-math: the generator's two words; v8-seed: what points to it; numpy: the same; node, pools: the first cache's variable
	form    form     // v8-math: how a number is made of the state
	left    uint64   // v8-math: the variable that says how many numbers are left
	was     []uint64 // v8-seed, programs: its numbers, which proved it
	old     []byte   // c-random, rust-rand, go-rand, go-source, numpy, java, twister: what it was
	twister twister
	rust    rustState
	java    javaState
	play    playState
	code    span   // openssl, programs: where its functions are
	spent   uint64 // node, pools: what says that all of the cache is used
	bytes   []span // node, pools, programs: the cache or the state itself, where its bytes are random
	context uint64 // node, pools: the module's, or the object, as V8 points to it
	filling uint64 // node: the variable that says that new bytes are on their way
	ended   bool   // node: what is left of a thread that has ended
	live    bool   // node: a thread may be using it, or new bytes be on their way
	small   bool   // v8-math: it is one of Chromium's
}

var errChanged = errors.New("it is not what was found there")

func fresh(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

// The name of the first cache of Node's crypto module, as V8 has it in memory
// once the module is loaded.
var moduleName = [2]uint64{binary.LittleEndian.Uint64([]byte("randomCa")), uint64('c') | uint64('h')<<8 | uint64('e')<<16}

// scan finds every generator the agent knows, each by facts that hold only for
// it. Each has a word in its first three that hardly any other memory has, and
// only where that is are its other facts looked at.
func (p *process) scan() ([]target, uint64, error) {
	var mu sync.Mutex
	var found []target
	caches, arrays := map[uint64]bool{}, map[uint64]uint64{} // the second with how many bytes they have
	known := map[uint64]bool{}
	pages := map[uint64]bool{} // where V8 may have one, and whether a context of JavaScript's is there
	module := false
	var stores []target                                  // that Bun may have
	var plays []target                                   // that Java may have
	var sources, moving []target                         // that Go may have, and those in the middle of a step
	var parts goSpans                                    // of Go's memory
	states, fronts := map[uint64]smallState{}, []front{} // that Chromium may have
	add := func(t target) {
		mu.Lock()
		if !known[t.at] {
			known[t.at] = true
			found = append(found, t)
		}
		mu.Unlock()
	}
	read, err := p.each(p.writable, func(b block) {
		for at := (b.at + v8Page - 1) &^ (v8Page - 1); at < b.at+uint64(b.fresh)*8; at += v8Page {
			if w := b.words[(at-b.at)/8:]; p.pointer(w[1]) || p.pointer(w[2]) || p.pointer(w[3]) {
				mu.Lock()
				pages[at] = false
				mu.Unlock()
			}
		}
		var types typeCache
		more := 2
		if p.rust || len(p.golang) > 0 {
			more = 2 * rustNear // what is before a word may be in the block before this one
		}
		if p.twister || len(p.golang) > 0 || p.boring {
			more = 640
		}
		for i, v := range b.words[:min(b.fresh+more, len(b.words))] {
			if p.java != nil && i > 0 && uint32(v) != 0 { // an object's class is its second word
				if t, ok := p.javaAt(b.at+uint64(i-1)*8, uint32(v)); ok && t.kind != kindJavaRandom {
					add(t)
				} else if !ok && (t.kind == kindSHA1PRNG || t.kind == kindDRBG) {
					mu.Lock()
					p.stateless = append(p.stateless, t)
					mu.Unlock()
				} else if ok && p.playing.Add(1) <= mostLeft {
					mu.Lock()
					plays = append(plays, t)
					mu.Unlock()
				}
			}
			if len(p.golang) > 0 && (v>>32 == goReady/8 || v>>32 == goNext) {
				t, ok, making := p.golangAt(b.words, i, b.at+uint64(i)*8)
				if ok {
					add(t)
				} else if making {
					mu.Lock()
					p.refilling = true
					mu.Unlock()
				}
			}
			if len(p.golang) > 0 && i > 0 && (v < uint64(goTable.n) || v == math.MaxUint64) {
				t, ok, making := p.goSourceAt(b.words, i, b.at+uint64(i)*8)
				if ok {
					mu.Lock()
					sources = append(sources, t)
					mu.Unlock()
				} else if making {
					mu.Lock()
					moving = append(moving, t)
					mu.Unlock()
				}
			}
			if len(p.golang) > 0 && v%goPage == 0 && v != 0 && i+goSpanWords <= len(b.words) {
				if s, ok := goSpanAt(b.words[i:]); ok {
					mu.Lock()
					parts = append(parts, s)
					mu.Unlock()
				}
			}
			if len(p.golang) > 0 && v-1 < 6 {
				if t, ok := p.goLeftAt(b.words, i, b.at+uint64(i)*8); ok {
					add(t)
				}
			}
			if p.boring && (uint32(v) == 13 || uint32(v) == 14) {
				t, ok, making := p.boringAt(b.words, i, b.at+uint64(i)*8)
				if ok {
					add(t)
				} else if making {
					mu.Lock()
					p.encrypts = true
					mu.Unlock()
				}
			}
			if p.chromium && v != 0 && i < b.fresh {
				at := b.at + uint64(i)*8
				if s, ok := smallStateAt(b.words, i, at); ok {
					mu.Lock()
					states[s.object] = s
					mu.Unlock()
				}
				if uint32(v) == 0 && v>>36 != 0 && v>>47 == 0 {
					mu.Lock()
					if len(fronts) < mostFronts {
						fronts = append(fronts, front{at, v})
					}
					mu.Unlock()
				}
			}
			if p.bun && v > 0 && v < storeSize {
				if t, ok := p.storeAt(b.words, i, b.at+uint64(i)*8); ok {
					mu.Lock()
					stores = append(stores, t)
					mu.Unlock()
				}
			}
			if len(p.numpy) > 0 && i > 0 && v>>47 == 0 && p.numpy.has(v) {
				t, ok, other := p.numpyAt(b.words, i)
				if ok {
					add(t)
				} else if other {
					mu.Lock()
					p.otherNumpy = true
					mu.Unlock()
				}
			}
			if p.twister && v != 0 && v <= 1<<32|624 && i > 0 {
				t, ok, making := p.twisterAt(b.words, i, b.at+uint64(i)*8)
				if ok {
					add(t)
					continue
				}
				if making {
					mu.Lock()
					p.refilling = true
					mu.Unlock()
				}
			}
			if v == 0 || v >= 1<<32 && v != smi(64) && v != moduleName[0] && v != chacha0 && v != chachaMiddle {
				continue
			}
			if p.rust {
				if t, ok := p.rustAt(b.words, i, b.at+uint64(i)*8); ok {
					add(t)
					continue
				}
			}
			if i >= 2 { // what this may be the third word of
				at := b.at + uint64(i-2)*8
				switch w := b.words[i-2:]; {
				case v == 1<<16 && p.isDRBG(w) && p.drbgCode(at) != span{}:
					if w[10] != 0 {
						add(target{kind: kindOpenSSL, pid: p.pid, at: at, of: at, code: p.drbgCode(at)})
						break
					}
					mu.Lock()
					p.making = "OpenSSL was making a generator"
					mu.Unlock()
				case v == moduleName[0] && len(w) > 3 && w[3]&0xFFFFFF == moduleName[1] && w[1]>>32 == 11:
					mu.Lock()
					module = true
					mu.Unlock()
				case v == mostMySQL && isMySQL(w):
					add(target{kind: kindMySQL, pid: p.pid, at: at, of: at, bytes: []span{{at, at + 16}}})
				}
			}
			if i >= b.fresh {
				continue
			}
			at := b.at + uint64(i)*8
			switch w := b.words[i:]; {
			case ofPool(v) && p.bytesOf(w, v) != 0:
				mu.Lock()
				for _, back := range []uint64{40, 48, 56} { // the object this is in; one of them is its start
					arrays[at-back] = v
				}
				mu.Unlock()
			case v == smi(64) && isDoubles(w):
				mu.Lock()
				caches[at-8] = true
				mu.Unlock()
			case v == chacha0 && p.statics.has(at) && len(w) > 16 && w[1] == chacha1:
				if isSQLite(w) {
					add(target{kind: kindSQLite, pid: p.pid, at: at, of: at, bytes: []span{{at + 16, at + 64}}})
					break
				}
				if makesSQLite(w) {
					mu.Lock()
					p.chacha = true
					mu.Unlock()
				}
			case v < 1<<32 && p.isPythonRandom(w, &types):
				add(target{kind: kindPython, pid: p.pid, at: at + 16, of: at})
			}
		}
	})
	parts = parts.sorted()
	for _, t := range sources {
		if !parts.apart(t.whole()) {
			add(t)
		}
	}
	for _, t := range moving {
		p.refilling = p.refilling || !parts.apart(t.whole())
	}
	for _, t := range p.playSeeds() {
		add(t)
	}
	if err == nil && len(plays) > 0 {
		held, more, wrong := p.heldPlays(plays)
		if p.playing.Load() <= mostLeft {
			p.playing.Store(int64(len(held)))
		}
		for _, t := range held[:min(len(held), mostPlays)] {
			add(t)
		}
		read, err = read+more, wrong
	}
	if err == nil && p.bun {
		sure, more, wrong := p.pointedTo(stores)
		others, wrongToo := p.rc4()
		for _, t := range append(sure, others...) {
			if t.kind == kindStore && t.bytes[0].to-t.bytes[0].from < storeSure {
				p.making = "Bun's store of random bytes was almost used up"
				continue
			}
			add(t)
		}
		read, err = read+more, errors.Join(wrong, wrongToo)
	}
	if err == nil && p.chromium {
		small, more, wrong := p.smallV8(states, fronts)
		for _, t := range small {
			add(t)
		}
		read, err = read+more, wrong
	}
	if err != nil || p.chromium || len(caches)+len(arrays) == 0 && !module && !p.node {
		return found, read, err
	}
	// A copy that is out of date is no reason for doubt when another, of the same
	// module, is as it should be.
	doubts, proven := map[uint64]error{}, map[uint64]bool{}
	pool := func(t target, stranger string) {
		switch {
		case t.kind != "":
			add(t)
		case stranger != "":
			mu.Lock()
			if !slices.Contains(p.strangers, stranger) {
				p.strangers = append(p.strangers, stranger)
			}
			mu.Unlock()
		}
	}
	again, err := p.each(pagesOf(pages), func(b block) {
		for i, v := range b.words[:min(b.fresh+1, len(b.words))] {
			if !isSmi(v, mostPool) && v != smi(math.MaxUint32) {
				continue
			}
			// length is of the array that a variable near this one holds, or 0.
			length := func(near int) uint64 {
				if near = i + near; near < 0 || near >= len(b.words) || !isTagged(b.words[near]) {
					return 0
				}
				return arrays[b.words[near]-1]
			}
			at := b.at + uint64(i)*8
			// The variable that holds the first cache comes before how much of it is used.
			before := length(-1)
			if before == intCache && isSmi(v, intCache) {
				ready, err := p.nodeCaches(at - 8)
				for _, t := range ready {
					mu.Lock()
					if err != nil {
						doubts[t.of] = err
					} else {
						proven[t.of] = true
					}
					mu.Unlock()
					if err == nil {
						add(t)
					}
				}
				if len(ready) > 0 {
					continue
				}
			}
			if before != 0 {
				pool(p.pool(at-8, before))
			}
			if i >= b.fresh {
				continue
			}
			if after := length(1); after != 0 {
				pool(p.pool(at+8, after))
			}
			if i > 0 && i+1 < len(b.words) && isSmi(b.words[i-1], math.MaxUint32) && isTagged(b.words[i+1]) && (length(2) == socketIOBytes || v == smi(math.MaxUint32)) {
				if t, ok := p.socketIO(at); ok {
					add(t)
				}
			}
			if i > 0 && i+1 < len(b.words) && countsNanoid(b.words[i-1], v, b.words[i+1]) {
				pool(p.nanoid(at))
			}
			// A context of JavaScript's globals holds, one after another, how many
			// numbers are left, the state and the store.
			w := b.words[i:]
			if v > smi(64) || len(w) < 3 || !isTagged(w[1]) || !isTagged(w[2]) || !caches[w[2]-1] {
				continue
			}
			t := target{kind: kindV8, pid: p.pid, at: w[2] - 1 + 16, of: w[2], state: w[1] - 1 + 16, left: b.at + uint64(i)*8}
			form, making := p.provesV8(t)
			if t.form = form; form > unused {
				add(t)
			}
			mu.Lock()
			if making {
				p.making = "Math.random was making its next numbers"
			}
			if form != 0 {
				pages[t.left&^(v8Page-1)], p.javascript = true, true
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
	if p.javascript || p.node {
		for _, t := range found {
			if t.context != 0 {
				pages[t.context&^(v8Page-1)] = true
			}
		}
		seeds, ended, sure := p.isolateGenerators(pages)
		for i, t := range found {
			found[i].ended = t.context != 0 && ended[t.context&^(v8Page-1)]
		}
		found, p.unseeded = append(found, seeds...), p.javascript && !sure
	}
	return found, read + again, err
}

// OpenSSL 3.0 to 4.1: struct prov_drbg_st of providers/implementations, from
// fork_id on. fork_id is the program's own pid; max_request is two words further.
// Until a new one has its first seed its reseed_time is 0, and its state an error.
func (p *process) isDRBG(w []uint64) bool {
	if len(w) < 16 || w[2] != 1<<16 || uint32(w[0]) != p.inside {
		return false
	}
	strength := uint32(w[1])
	return (strength == 128 || strength == 192 || strength == 256) &&
		w[9]>>32 <= 1<<24 && // reseed_interval
		(w[10] > 1e9 && w[10] < 1<<33 || w[10] == 0 && uint32(w[15]) == 2) && // reseed_time
		w[11] <= 1<<20 && // reseed_time_interval
		uint32(w[15]) <= 2 // state
}

// drbgCode proves a DRBG by its four functions, which must lie in a file's code,
// and answers where they and those that call them are. Before 3.4 the struct has
// one more pointer between them and fork_id.
func (p *process) drbgCode(forkIDAt uint64) span {
	for _, back := range []uint64{112, 120} {
		f, err := p.words(forkIDAt-back+16, 4)
		if err == nil && !slices.ContainsFunc(f, func(at uint64) bool { return !p.code.has(at) }) {
			return span{slices.Min(f) - 2*page, slices.Max(f) + 4*page}
		}
	}
	return span{}
}

// typeCache is what is known of some types of Python's: many a small number
// begins what may be an object, and the same few types come again and again.
type typeCache [64]struct {
	at uint64
	is bool // a random.Random, or the class in C under it
}

func (c *typeCache) isRandom(p *process, at uint64) bool {
	known := &c[at>>4%64]
	if known.at != at {
		known.at, known.is = at, false
		if p.writable.has(at) {
			pointer, _ := p.words(at+24, 1)
			name, _ := p.read(pointer[0], 24)
			name, _, _ = bytes.Cut(name, []byte{0})
			n := string(name)
			known.is = n == "Random" || n == "random.Random" || n == "_random.Random"
		}
	}
	return known.is
}

// CPython: random.Random is an object head, an index and 624 words.
func (p *process) isPythonRandom(w []uint64, types *typeCache) bool {
	if len(w) < 315 || w[0] >= 1<<32 || uint32(w[2]) < 1 || uint32(w[2]) > 624 || w[1] == 0 || w[1]&7 != 0 {
		return false
	}
	// Of eight random words hardly one begins with 16 zeros, as all pointers and small
	// numbers do. Without this most of the time would go into asking for types.
	large := 0
	for _, v := range w[3:11] {
		if v>>48 != 0 {
			large++
		}
	}
	if large < 5 || !types.isRandom(p, w[1]) {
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
		if err != nil || !p.isDRBG(w) || p.drbgCode(t.at) != t.code {
			return errChanged
		}
		return write(t.at, make([]byte, 4))
	case kindV8:
		if t.small {
			store, state, err := p.freshSmall(t)
			if err != nil {
				return err
			}
			if store != nil {
				if err := write(t.at, store); err != nil {
					return err
				}
			}
			return write(t.state, state)
		}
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
		if err != nil || !p.isPythonRandom(w, new(typeCache)) {
			return errChanged
		}
		return write(t.at, append([]byte{0x70, 2, 0, 0}, fresh(624*4)...)) // index 624: make new numbers first
	case kindRedis, kindNginx, kindPostgres, kindMySQL, kindSQLite, kindPHP:
		at, b, err := p.freshPrograms(t)
		if err != nil {
			return err
		}
		return write(at, b)
	case kindJavaRandom:
		return p.repairPlay(t, write)
	case kindSHA1PRNG, kindDRBG:
		return p.repairJava(t, write)
	case kindRust:
		at, b, err := p.freshRust(t)
		if err != nil {
			return err
		}
		return write(at, b)
	case kindTwister:
		b, err := p.freshTwister(t)
		if err != nil {
			return err
		}
		return write(t.at, b)
	case kindGo:
		b, err := p.freshGo(t)
		if err != nil {
			return err
		}
		return write(t.at, b)
	case kindGoLeft:
		b, err := p.freshGoLeft(t)
		if err != nil {
			return err
		}
		return write(t.at, b)
	case kindBoring:
		b, err := p.freshBoring(t)
		if err != nil {
			return err
		}
		return write(t.at, b)
	case kindStore, kindRC4:
		b, err := p.freshBun(t)
		if err != nil {
			return err
		}
		return write(t.at, b)
	case kindGoSource:
		if old, err := p.read(t.at-16, len(t.old)); err != nil || !bytes.Equal(old, t.old) {
			return errChanged
		}
		return write(t.at, fresh(len(t.old)-16))
	case kindNumpy:
		if s, ok := p.numpyState(t.state); !ok || !bytes.Equal(bytesOf(s), t.old) {
			return errChanged
		}
		if err := write(t.at, fresh(16)); err != nil {
			return err
		}
		return write(t.state+12, fresh(4)) // half of a number may be left for the next one of 32 bits
	case kindC:
		if old, err := p.read(t.at, len(t.old)); err != nil || !bytes.Equal(old, t.old) {
			return errChanged
		}
		b := fresh(len(t.old))
		b[0] |= 1 // of what random() adds up one must be odd
		return write(t.at, b)
	default:
		if !slices.ContainsFunc(p.again(t), func(a target) bool { return a.at == t.at && slices.Equal(a.bytes, t.bytes) }) {
			return errChanged
		}
		if !t.live || len(t.bytes) == 0 {
			return write(t.at, binary.LittleEndian.AppendUint64(nil, t.spent))
		}
		// A thread may have the variable in hand, so that writing it is lost or worse.
		// New bytes are right at any moment. But where nothing says that a thread is
		// there it may have ended, and the bytes be someone else's.
		for _, cache := range t.bytes {
			if err := write(cache.from, fresh(int(cache.to-cache.from))); err != nil {
				return err
			}
		}
		return nil
	}
}
