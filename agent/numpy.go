package main

import "regexp"

// numpy's default_rng() has a PCG64, of 16 bytes. But who draws from it goes through a
// struct with where the state is and four functions, and the state begins with where
// it goes on, which is right behind. So it proves itself by where it is, and by whose
// functions they are.
const kindNumpy = "numpy-random"

var numpyFile = regexp.MustCompile(`/numpy/random/_(pcg64|philox|sfc64)\.`)

// numpyState is what numpy has of a PCG64: where its state is, half a number that may
// be left, the state, and what it adds each time, which is odd.
func (p *process) numpyState(at uint64) (s []uint64, ok bool) {
	if at%8 != 0 || !p.writable.has(at) || !p.writable.has(at+7*8-1) {
		return
	}
	s, err := p.words(at, 7)
	if err != nil {
		return nil, false
	}
	i := (s[0] - at) / 8 // it lies at an address that 16 divides
	return s, (s[0] == at+16 || s[0] == at+24) && s[0]%16 == 0 && uint32(s[1]) <= 1 && s[i+2]&1 == 1
}

// numpyAt is the generator whose first function this word is, or whether it is one of
// numpy's that the agent does not know.
func (p *process) numpyAt(w []uint64, i int) (t target, ok, other bool) {
	if i+4 > len(w) || !p.writable.has(w[i-1]) {
		return
	}
	of, _ := p.numpy.of(w[i])
	for _, f := range w[i : i+4] {
		if !of.has(f) {
			return
		}
	}
	if !p.pcg.has(w[i]) {
		return t, false, true
	}
	s, ok := p.numpyState(w[i-1])
	if !ok {
		return t, false, false
	}
	return target{kind: kindNumpy, pid: p.pid, at: s[0], of: s[0], state: w[i-1], old: bytesOf(s), bytes: []span{{s[0], s[0] + 16}}}, true, false
}
