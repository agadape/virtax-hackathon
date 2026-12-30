package main

import (
	"cmp"
	"encoding/binary"
	"math"
	"math/bits"
	"slices"
	"time"
)

// V8 in Chromium is not as in Node: all its objects lie within 4 GB, its cage, and
// what points to one is only the lower half of its address. The cage begins where that
// half is 0, and V8's isolate begins with where.
//
// A page's context keeps three things for Math.random, one after the other: how many
// numbers are left, the state, and the 64 numbers that were made of it. As in Node the
// state must follow from those. By Chromium 160 there are no numbers any more, and in
// their place is undefined. But V8 makes both halves of a new state of one seed. So going
// back from the state must lead to two that belong together.
const (
	stateLong   = 16
	storeLong   = 64
	mostTurns   = 1 << 22 // so far back the agent goes
	lowObjects  = 1 << 20 // below this V8 has what every page needs, as undefined
	undefined   = 0x11    // the first of it, wherever the cage is
	mostFronts  = 1 << 20
	isolateLong = 1 << 20 // with room to spare: with its tables it is some 100 KB
)

// smallState is what may be such a state, by where the object is that it is in.
type smallState struct{ object, s0, s1 uint64 }

// front is where a cage's address is.
type front struct{ at, cage uint64 }

// smallStateAt is what in a block may be the state of a page's Math.random and begins
// with this word or in its middle: a map, a length of 16, and 16 bytes that are no small
// numbers, or 0 as long as the page asked for none.
func smallStateAt(w []uint64, i int, at uint64) (s smallState, ok bool) {
	isLong := func(n uint32) bool { return n == stateLong || n == 2*stateLong } // the second is a small integer of V8's
	kind := uint32(w[i])
	switch v := w[i]; {
	case isLong(uint32(v>>32)) && i+2 < len(w):
		s = smallState{at, w[i+1], w[i+2]}
	case i > 0 && isLong(uint32(v)) && i+2 < len(w):
		kind = uint32(w[i-1] >> 32)
		s = smallState{at - 4, v>>32 | w[i+1]<<32, w[i+1]>>32 | w[i+2]<<32}
	default:
		return
	}
	return s, kind&3 == 1 && kind < lowObjects &&
		(s.s0|s.s1 == 0 || s.s0>>44 != 0 && s.s1>>44 != 0 && bits.OnesCount64(s.s0)+bits.OnesCount64(s.s1) > 32)
}

// inContext is whether this place is in a context as big as that of a page's globals.
func (p *process) inContext(at uint64) bool {
	const most = 2000
	from := max(at&^math.MaxUint32, at-4*most)
	b, err := p.read(from, int(at-from))
	if err != nil {
		return false
	}
	w := func(i int) uint32 { return binary.LittleEndian.Uint32(b[i*4:]) }
	for i := len(b)/4 - 4; i >= 0; i-- { // its map, how long it is, what its scope is, and none around it
		if w(i)&3 == 1 && w(i+1)&1 == 0 && w(i+1) > 2*200 && w(i+1) < 2*most && len(b)/4-i-2 < int(w(i+1)/2) && w(i+2)&3 == 1 && (w(i+3) == 0 || w(i+3)&3 == 1) {
			return true
		}
	}
	return false
}

// smallMath is the Math.random of a page's context that has the state at this place in
// its three. lost is whether there is one that does not prove itself.
func (p *process) smallMath(left, state, store uint32, at uint64, s smallState) (t target, making, lost bool) {
	cage := at &^ math.MaxUint32
	t = target{kind: kindV8, pid: p.pid, state: s.object + 8, left: at - 4, small: true}
	if left&1 != 0 || left > 2*storeLong || store&3 != 1 {
		return
	}
	if store == undefined {
		t.at, t.of = t.state, t.state
		switch {
		case left != 0 || !p.inContext(at):
		case s.s0|s.s1 == 0:
			t.form = unused
		case seeded(s.s0, s.s1, mostTurns):
			t.form = sum53
		default:
			lost = true
		}
		return
	}
	b, err := p.read(cage+uint64(store)-1, 8+storeLong*8)
	if err != nil {
		return
	}
	if long := binary.LittleEndian.Uint32(b[4:]); long == storeLong || long == 2*storeLong {
		t.at = cage + uint64(store) - 1 + 8
		t.of = t.at
		if t.form, making = follows(s.s0, s.s1, wordsOf(b[8:])); t.form == unused && !p.inContext(at) {
			t.form = 0
		}
	}
	return
}

func wordsOf(b []byte) (w []uint64) {
	for ; len(b) >= 8; b = b[8:] {
		w = append(w, binary.LittleEndian.Uint64(b))
	}
	return
}

// pageState is what V8 makes a page's first state of a seed.
func pageState(seed uint64) (s0, s1 uint64) { return mix(seed), mix(^seed) }

// seeded is whether a state comes from a seed of V8's, at most so many turns after it.
func seeded(s0, s1 uint64, turns int) bool {
	for range turns {
		if mix(^unmix(s0)) == s1 {
			return true
		}
		s0, s1 = unstep(s0, s1), s0
	}
	return false
}

// smallV8 finds every page's Math.random, and what seeds those of pages that are still
// to come.
func (p *process) smallV8(states map[uint64]smallState, fronts []front) (found []target, read uint64, err error) {
	if len(states) == 0 {
		return
	}
	var within spans // the cages
	for _, in := range p.writable {
		for at := range states {
			if cage := at &^ math.MaxUint32; in.from >= cage && in.from < cage+1<<32 {
				within = append(within, in)
				break
			}
		}
	}
	var near [1 << 16]bool // most words point to none of the states
	hash := func(v uint32) uint32 { return v * 0x9E3779B1 >> 16 }
	for at := range states {
		near[hash(uint32(at)+1)] = true
	}
	type three struct {
		left, state, store uint32
		at                 uint64
	}
	threes, done := make(chan three, 1024), make(chan bool)
	cages, unknown := map[uint64]bool{}, false // that there is one as this, but with another thing for its numbers
	go func() {
		for t := range threes {
			one, making, lost := p.smallMath(t.left, t.state, t.store, t.at, states[t.at&^math.MaxUint32+uint64(t.state)-1])
			if making {
				p.making = "Math.random was making its next numbers"
			}
			if lost { // it was changing it, or did so too often since it was seeded
				p.refilling = true
			}
			unknown = unknown || t.left == 0 && t.store < lowObjects && t.store != undefined
			if one.form != 0 {
				cages[t.at&^math.MaxUint32] = true
			}
			if one.form > unused && !making && !slices.ContainsFunc(found, func(f target) bool { return f.at == one.at }) {
				found = append(found, one)
			}
		}
		close(done)
	}()
	is := func(v uint32, at uint64) bool {
		if v&3 != 1 || !near[hash(v)] {
			return false
		}
		_, ok := states[at&^math.MaxUint32+uint64(v)-1]
		return ok
	}
	read, err = p.each(within, func(b block) {
		for i, v := range b.words[:b.fresh] {
			at := b.at + uint64(i)*8
			if i > 0 && is(uint32(v), at) {
				threes <- three{uint32(b.words[i-1] >> 32), uint32(v), uint32(v >> 32), at}
			}
			if i+1 < len(b.words) && is(uint32(v>>32), at) {
				threes <- three{uint32(v), uint32(v >> 32), uint32(b.words[i+1]), at + 4}
			}
		}
	})
	close(threes)
	<-done
	p.unseeded = unknown && len(cages) == 0
	for cage := range cages {
		if seeds := p.smallSeeds(cage, fronts); len(seeds) > 0 {
			found = append(found, seeds...)
		} else {
			p.unseeded = true
		}
	}
	return
}

// smallSeeds are what seeds Math.random in the isolates of a cage.
func (p *process) smallSeeds(cage uint64, fronts []front) (found []target) {
	give := time.Now().Add(400 * time.Millisecond)
	slices.SortFunc(fronts, func(a, b front) int { return cmp.Compare(a.at, b.at) })
	var may []target // in the order of how far they are from a front
	tried := map[uint64]bool{}
	const part = 64 << 10
	for far := uint64(0); far < isolateLong && len(found) == 0; far += part {
		for i, front := range fronts {
			if front.cage != cage || i > 0 && fronts[i-1].cage == cage && front.at-fronts[i-1].at < page || time.Now().After(give) {
				continue
			}
			isolate, _ := p.words(front.at+far, part/8)
			for j, held := range isolate {
				if !p.pointer(held) || tried[held] {
					continue
				}
				tried[held] = true
				if w, err := p.words(held, 3); err == nil && maySeed(w) {
					t := target{kind: kindSeed, pid: p.pid, at: held, of: held, state: front.at + far + uint64(j)*8, was: w}
					if may = append(may, t); seeds(w, false) {
						found = append(found, t)
					}
				}
			}
		}
	}
	for _, t := range may { // that it is old takes 20 ms or so to prove
		if len(found) == 0 && time.Now().Before(give) && seeds(t.was, true) {
			found = append(found, t)
		}
	}
	return
}

// freshSmall is another state, and the numbers that lead to it, if the page keeps any.
func (p *process) freshSmall(t target) (store, state []byte, err error) {
	w, err := p.words(t.state, 2)
	if err != nil {
		return nil, nil, err
	}
	if t.at == t.state {
		if !seeded(w[0], w[1], mostTurns) {
			return nil, nil, errChanged
		}
		s0, s1 := pageState(binary.LittleEndian.Uint64(fresh(8))) // so that it proves itself in the next copy too
		return nil, binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, s0), s1), nil
	}
	b, err := p.read(t.at, storeLong*8)
	if err != nil {
		return nil, nil, err
	}
	if form, making := follows(w[0], w[1], wordsOf(b)); form != t.form || making {
		return nil, nil, errChanged
	}
	store, state = numbers(t.form)
	return store, state, nil
}

// mathInHand is whether a thread has a state in its registers, or near the top of its
// stack. It may be about to write what follows from that. sure is whether each told.
func (p *process) mathInHand(threads []thread, stacks [][]uint64, found []target) (used, sure bool) {
	states := map[uint64]bool{}
	for _, t := range found {
		if t.small {
			w, _ := p.words(t.state, 2)
			states[w[0]], states[w[1]] = true, true
		}
	}
	if len(states) == 0 {
		return false, true
	}
	asked := false
	for i, one := range threads {
		if !one.running {
			continue
		}
		has, err := registers(one.id)
		if err != nil {
			return false, false
		}
		asked = true
		used = used || slices.ContainsFunc(append(has, stacks[i][:min(len(stacks[i]), 64)]...), func(w uint64) bool { return states[w] })
	}
	return used, !asked || settled()
}
