package main

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"regexp"
	"slices"
)

// Bun has three generators that make secrets, and since 1.5.0 each proves itself.
//
// Its BoringSSL has one for each thread. From that Bun keeps 2048 bytes ready, for UUIDs and small requests. What it gave out
// it makes zero, and it counts how much that is.
//
// WebKit has an RC4, whose state is all 256 bytes in some order, and how much it may
// still give before it takes new randomness.
//
// Nothing tells whether a thread is making a key, for Bun does not name its functions.
// So there must be none at work.
const (
	kindStore = "bun-store"
	kindRC4   = "bun-rc4"

	storeSize = 2048
	storeSure = 64 // bytes that are left, from which on they show that they are random
	rc4Most   = 1600000
)

var (
	bun      = regexp.MustCompile(`/bun$`)
	bunText  = regexp.MustCompile(`Bun v(\d+\.\d+\.\d+) `)
	knownBun = []string{"1.5.0"} // each tried
)

// bunIn is the version of the Bun in a file, if the agent knows it. What it looks for
// begins with a plain text, for else 100 MB take five seconds.
func bunIn(whole []byte) string {
	for _, m := range bunText.FindAllSubmatch(whole, -1) {
		if v := string(m[1]); slices.Contains(knownBun, v) {
			return v
		}
	}
	return ""
}

// isStore is whether 2048 bytes are zero as far as they are given out, and random from
// there on. Fewer than storeSure prove little: a list that has hardly anything in it,
// with a count behind, looks the same. So whoever has such a one must look again.
func isStore(w []uint64, used uint64) bool {
	for i, v := range w[:storeSize/8] {
		switch from := uint64(i) * 8; {
		case from+8 <= used && v != 0:
			return false
		case from < used && from+8 > used && v<<(64-8*(used-from)) != 0:
			return false
		case from >= used && v == 0:
			return false
		}
	}
	left := w[(used+7)/8 : storeSize/8]
	small, high := 0, 0
	for _, v := range left {
		if v>>48 == 0 { // as in addresses
			small++
		}
		high += bits.OnesCount64(v & 0x8080808080808080)
	}
	if used%8 != 0 && w[used/8] == 0 {
		return false
	}
	if storeSize-used < storeSure {
		return len(left) == 0 || small < len(left)
	}
	// Half of random bytes have their highest bit set, and none of a text.
	return small <= 2 && high > len(left) && high < 7*len(left)
}

// storeAt is the store that has in the word behind it how much of it is given out. What
// Bun has of one is where it begins, so somewhere must be a word that says that.
func (p *process) storeAt(w []uint64, i int, at uint64) (t target, ok bool) {
	from := i - storeSize/8
	if from < 0 || !isStore(w[from:], w[i]) {
		return
	}
	begins := at - storeSize
	left := span{begins + w[i], at}
	return target{kind: kindStore, pid: p.pid, at: left.from, of: begins, state: at,
		old: append(bytesOf(w[i:i+1]), bytesOf(w[from:i])[w[i]:]...), bytes: []span{left}}, true
}

// pointedTo are those of the stores that some word points to.
func (p *process) pointedTo(stores []target) (found []target, read uint64, err error) {
	if len(stores) == 0 {
		return
	}
	is := make([]bool, len(stores))
	hit := make(chan int, 1024)
	done := make(chan bool)
	go func() {
		for i := range hit {
			is[i] = true
		}
		close(done)
	}()
	low, high := stores[0].of, stores[0].of
	for _, t := range stores {
		low, high = min(low, t.of), max(high, t.of)
	}
	read, err = p.each(p.writable, func(b block) {
		for _, v := range b.words[:b.fresh] {
			if v < low || v > high {
				continue
			}
			for i, t := range stores {
				if t.of == v {
					hit <- i
				}
			}
		}
	})
	close(hit)
	<-done
	for i, t := range stores {
		if is[i] {
			found = append(found, t)
		}
	}
	return
}

// isRC4 is whether there are 256 bytes that are each another, and how much it may give.
func isRC4(b []byte) bool {
	var seen [256]bool
	for _, v := range b[3 : 3+256] {
		if seen[v] {
			return false
		}
		seen[v] = true
	}
	return binary.LittleEndian.Uint32(b[260:]) <= rc4Most
}

// rc4 are WebKit's, which are among the variables: a lock of one byte, two places in
// the 256 bytes, those, and what it may still give.
func (p *process) rc4() (found []target, err error) {
	const size = 264
	for _, s := range p.statics {
		b, err := p.read(s.from, int(s.to-s.from))
		if err != nil {
			return nil, err
		}
		for i := 0; i+size <= len(b); i += 4 {
			if b[i+3] != b[i+4] && b[i+4] != b[i+5] && b[i] <= 3 && isRC4(b[i:]) {
				at := s.from + uint64(i)
				found = append(found, target{kind: kindRC4, pid: p.pid, at: at + 260, of: at, old: slices.Clone(b[i : i+size])})
			}
		}
	}
	return
}

// freshBun is what to write into one, once it is again proven to be there.
func (p *process) freshBun(t target) ([]byte, error) {
	from, n := t.of, len(t.old)
	switch t.kind {
	case kindStore:
		if used, err := p.read(t.state, 8); err != nil || !bytes.Equal(used, t.old[:8]) {
			return nil, errChanged
		}
		if left, err := p.read(t.at, n-8); err != nil || !bytes.Equal(left, t.old[8:]) {
			return nil, errChanged
		}
		return fresh(n - 8), nil
	}
	if now, err := p.read(from, n); err != nil || !bytes.Equal(now, t.old) {
		return nil, errChanged
	}
	return make([]byte, 4), nil // WebKit's may give nothing before it takes new randomness
}
