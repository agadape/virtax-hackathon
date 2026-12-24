package main

import (
	"errors"
	"maps"
	"math"
	"slices"
	"time"
)

// What the agent knows of V8's memory, in Node 20 to 26.

const (
	v8Page      = 1 << 18
	inlineNames = 75 // from so many variables on, their names are in a hash table
	mostNames   = 1 << 14
	intCache    = 6 * 1024
	uuidBatch   = 128
)

// pagesOf are the parts of memory that these pages are, those side by side as one.
func pagesOf(pages map[uint64]bool) (parts spans) {
	for _, at := range slices.Sorted(maps.Keys(pages)) {
		if last := len(parts) - 1; last >= 0 && parts[last].to == at {
			parts[last].to += v8Page
		} else {
			parts = append(parts, span{at, at + v8Page})
		}
	}
	return
}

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

// variables finds the context that the variable at `at` is in, if its name there
// is one of those, and answers where it and each variable of it is. A context is a
// map, a length, a description of the scope, the context around it, for some
// scopes an extension, then the variables. The description has their names.
func (p *process) variables(at uint64, one func(name string) bool) (context uint64, found map[string]uint64) {
	from := at &^ (v8Page - 1)
	before, err := p.words(from, int(at-from)/8)
	if err != nil {
		return
	}
	for i := len(before) - 4; i >= 0; i-- {
		w, head := before[i:], from+uint64(i)*8
		slot := (at-head)/8 - 2
		if !isTagged(w[0]) || !isSmi(w[1], mostNames) || w[1]>>32 <= slot || !isTagged(w[2]) || !isTagged(w[3]) {
			continue
		}
		names := p.names(w[2]-1, w[1]>>32)
		first := uint64(3)
		if w[1]>>32 == uint64(len(names))+2 { // it is too short for an extension
			first = 2
		}
		for ; first >= 2; first-- {
			if object := names[slot-first]; object == 0 || !one(p.text(object)) {
				continue
			}
			found = map[string]uint64{}
			for index, object := range names {
				found[p.text(object)] = head + (2+first+index)*8
			}
			return head, found
		}
	}
	return
}

// names are the names' places in the description of a scope whose context has
// this length, by the variables' numbers.
func (p *process) names(info, length uint64) map[uint64]uint64 {
	w, err := p.words(info, 4)
	if err != nil || !isTagged(w[0]) || !isSmi(w[3], mostNames) {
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
	if err != nil || !isTagged(table[0]) || !isSmi(table[4], 4*mostNames) || table[2] != smi(count) || table[1] != smi(3+2*(table[4]>>32)) {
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

// pointer is whether a word points to memory of the program's own.
func (p *process) pointer(w uint64) bool { return w != 0 && w&7 == 0 && p.writable.has(w) }

// bytesOf is where the bytes of a typed array of this length are, or 0, by its
// words from byte_length on: in Node 20 and 22 there are flags next, then comes
// its length, which Node 26 leaves out, and external_pointer and base_pointer.
func (p *process) bytesOf(w []uint64, length uint64) uint64 {
	for i := 2; i <= 3 && i+1 < len(w) && w[0] == length; i++ {
		if (w[i-1] == length || isTagged(w[i-1])) && w[i+1] == 0 && p.writable.has(w[i]) && p.writable.has(w[i]+length-1) {
			return w[i]
		}
	}
	return 0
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
	for i := 5; i <= 7; i++ {
		if at := p.bytesOf(w[i:], length); at != 0 {
			return at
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
	context, v := p.variables(at, func(name string) bool { return name == "randomCache" })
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
	ints := target{kind: kindInt, pid: p.pid, at: v["randomCacheOffset"], of: p.typedArray(at, intCache), state: at, spent: smi(intCache), context: context + 1, filling: v["asyncCacheFillInProgress"]}
	if ints.of == 0 {
		return nil, nil // the module of a thread that has ended, whose bytes are gone
	}
	uuids := target{kind: kindUUID, pid: p.pid, at: v["uuidBatch"], of: ints.of, state: at, spent: 0, context: ints.context}
	filling, batch := value("asyncCacheFillInProgress"), value("uuidBatch")
	if !isSmi(value("randomCacheOffset"), intCache) || !isTagged(filling) || value("kBatchSize") != smi(uuidBatch) || !isSmi(batch, uuidBatch-1) {
		return []target{ints}, errors.New("Node's crypto module is not as the agent knows it")
	}
	for _, name := range []string{"randomCache", "asyncRandomCache"} { // the second since Node 26
		if from := p.typedArray(v[name], intCache); p.isRandom(from, intCache) {
			ints.bytes = append(ints.bytes, span{from, from + intCache})
		}
	}
	// The last UUID may still be in the making, and one of version 7 has the time in
	// its first six bytes.
	if from := p.typedArray(v["uuidData"], 16*uuidBatch); p.isRandom(from, 16*uuidBatch) {
		last := from + 16*(batch>>32)
		uuids.bytes = []span{{from, last}, {last + 6, from + 16*uuidBatch}}
	}
	return []target{ints, uuids}, nil
}

// isRandom is whether the bytes there look random, as those of a cache do once it
// is filled. Where a thread has ended they may be anything else by now.
func (p *process) isRandom(at, length uint64) bool {
	w, err := p.words(at, int(length/8))
	var times [256]int
	for i := 1; i < len(w); i += 2 { // a UUID of version 7 has the time in the word before
		for j := range 8 {
			times[byte(w[i]>>(8*j))]++
		}
	}
	return err == nil && slices.Max(times[:]) <= 16+len(w)/16 && !slices.ContainsFunc(w, p.writable.has)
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

// isolateGenerators finds what seeds Math.random in every isolate that has one of
// the pages: a page names its heap, a part of the isolate, and as far from every
// heap is its isolate's pointer to the generator. An isolate that has ended leaves
// its pages, and where it was may be anything by now. So only what the numbers
// prove is taken for a generator. It answers also which pages are of isolates
// that have ended, and whether all that leaves no doubt.
//
// An isolate that is being born has its generator before it has a context. So the
// pages are also those that only may be V8's, which are not marked, and leave no
// doubt when they are not.
func (p *process) isolateGenerators(pages map[uint64]bool) (found []target, ended map[uint64]bool, sure bool) {
	heaps := [2]map[[3]uint64][]uint64{{}, {}} // those of a page with a context, and others
	for page, marked := range pages {
		head, _ := p.words(page, 4)
		about, _ := p.words(head[1], 9)
		heap, all := [3]uint64{head[2], head[3], about[8]}, heaps[1] // in Node 20, in 22, and since 24
		if marked {
			all = heaps[0]
		}
		all[heap] = append(all[heap], page)
	}
	search, ages := heaps[0], []bool{false, true} // that they are old takes 20 ms or so to prove
	if len(search) == 0 {
		search, ages = heaps[1], ages[:1] // the first isolate of a process that is being born
	}
	which, distance, give := -1, uint64(0), time.Now().Add(300*time.Millisecond)
	for _, old := range ages {
		tried := map[uint64]bool{}
		for heap := range search {
			for i, at := range heap {
				if which >= 0 || tried[at] || !p.pointer(at) {
					continue
				}
				tried[at] = true
				isolate, _ := p.words(at, 64<<10/8)
				for j, held := range isolate {
					if !p.pointer(held) || time.Now().After(give) {
						continue
					}
					if w, err := p.words(held, 3); err == nil && (!old || maySeed(w)) && seeds(w, old) {
						which, distance = i, uint64(j)*8
						break
					}
				}
			}
		}
	}
	if which < 0 {
		return nil, nil, false
	}
	ended, sure = map[uint64]bool{}, true
	is := map[uint64]bool{0: false} // whether there is a generator, by where
	for i, all := range heaps {
		marked := i == 0
		for heap, pages := range all {
			place := heap[which] + distance
			held, _ := p.words(place, 1) // 0 where nothing can be read
			at := held[0]
			if _, known := is[at]; !known {
				w, err := p.words(at, 3)
				is[at] = err == nil && p.pointer(at) && seeds(w, marked)
				switch {
				case is[at]:
					found = append(found, target{kind: kindSeed, pid: p.pid, at: at, of: at, state: place, was: w})
				case marked && err == nil && p.pointer(at) && maySeed(w): // else the isolate has ended, and this is something else
					sure = false
				}
			}
			for _, page := range pages {
				ended[page] = !is[at]
			}
		}
	}
	return
}
