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
// BoringSSL has one for each thread. What it encrypts with is AES with a key of 256
// bits, as 15 keys that follow from the first two. It remembers which fork it was
// seeded in, and reseeds when that is another.
//
// From that Bun keeps 2048 bytes ready, for UUIDs and small requests. What it gave out
// it makes zero, and it counts how much that is.
//
// WebKit has an RC4, whose state is all 256 bytes in some order, and how much it may
// still give before it takes new randomness.
//
// Nothing tells whether a thread is making a key, for Bun does not name its functions.
// So there must be none at work.
const (
	kindBoring = "bun-boringssl"
	kindStore  = "bun-store"
	kindRC4    = "bun-rc4"

	aesWords  = 60 // of 4 bytes, for 256 bits
	storeSize = 2048
	storeSure = 64 // bytes that are left, from which on they show that they are random
	rc4Most   = 1600000
)

var (
	bun      = regexp.MustCompile(`/bun$`)
	bunText  = regexp.MustCompile(`\b(?:Bun/|Bun v|bun-v)(\d+\.\d+\.\d+)\b`)
	knownBun = []string{"1.5.0"} // each tried
)

// bunIn is the version of the Bun in a file, if the agent knows it.
func bunIn(whole []byte) string {
	for _, m := range bunText.FindAllSubmatch(whole, -1) {
		if v := string(m[1]); slices.Contains(knownBun, v) {
			return v
		}
	}
	return ""
}

// aesBox is what AES puts for each byte: its inverse, turned four times.
var aesBox = func() (box [256]byte) {
	p, q := byte(1), byte(1)
	for {
		p ^= p<<1 ^ p>>7*0x1B // times 3
		q ^= q << 1           // and divided by 3
		q ^= q << 2
		q ^= q << 4
		q ^= q >> 7 * 0x09
		box[p] = q ^ bits.RotateLeft8(q, 1) ^ bits.RotateLeft8(q, 2) ^ bits.RotateLeft8(q, 3) ^ bits.RotateLeft8(q, 4) ^ 0x63
		if p == 1 {
			box[0] = 0x63
			return
		}
	}
}()

// aesKeys are all that follow from a key of 256 bits.
func aesKeys(key []byte) []byte {
	all := slices.Clone(key)
	for i, round := 8, byte(1); i < aesWords; i++ {
		t := slices.Clone(all[4*i-4:])
		if i%8 == 0 {
			t = []byte{aesBox[t[1]] ^ round, aesBox[t[2]], aesBox[t[3]], aesBox[t[0]]}
			round <<= 1
		} else if i%8 == 4 {
			t = []byte{aesBox[t[0]], aesBox[t[1]], aesBox[t[2]], aesBox[t[3]]}
		}
		for j := range t {
			all = append(all, t[j]^all[4*(i-8)+j])
		}
	}
	return all
}

// boringAt is BoringSSL's that has in this word how many rounds it encrypts in, or
// whether one there was taking a new key. After that come the two functions it
// encrypts with, a counter of 16 bytes, how often it gave since it was seeded, whether
// it takes seeds of any length, the fork, and how often again.
func (p *process) boringAt(w []uint64, i int, at uint64) (t target, ok, making bool) {
	if rounds := uint32(w[i]); rounds != 13 && rounds != 14 || i < aesWords/2 || i+8 >= len(w) ||
		!p.code.has(w[i+1]) || !p.code.has(w[i+2]) || w[i+5] > 1<<32 || uint32(w[i+6]) > 1 || uint32(w[i+8]) > 4096 {
		return
	}
	keys := bytesOf(w[i-aesWords/2 : i])
	if !bytes.Equal(aesKeys(keys[:32]), keys) {
		return t, false, true
	}
	fork := at + 7*8
	return target{kind: kindBoring, pid: p.pid, at: fork, of: fork, state: at, old: bytesOf(w[i-aesWords/2 : i+8])}, true, false
}

// isStore is whether 2048 bytes are zero as far as they are given out, and random from
// there on. Fewer than storeSure prove little: a list of zeros with its length before
// it and a word behind looks the same. So whoever has such a one must look again.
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

// storeAt are the stores that may have in this word how much of them is given out. What
// Bun has of one is where it begins, so somewhere must be a word that says that.
func (p *process) storeAt(w []uint64, i int, at uint64) (found []target) {
	for _, from := range []int{i + 1, i - storeSize/8} {
		if from < 0 || from+storeSize/8 > len(w) || !isStore(w[from:], w[i]) {
			continue
		}
		begins := at + uint64(from-i)*8
		left := span{begins + w[i], begins + storeSize}
		found = append(found, target{kind: kindStore, pid: p.pid, at: left.from, of: min(at, begins), state: at,
			old: append(bytesOf(w[i:i+1]), bytesOf(w[from : from+storeSize/8])[w[i]:]...), bytes: []span{left}})
	}
	return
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
	case kindBoring:
		from = t.state - aesWords/2*8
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
	if t.kind == kindRC4 {
		return make([]byte, 4), nil // it may give nothing before it takes new randomness
	}
	// Another than any that was here, for this may be the copy of a copy.
	fork := fresh(8)
	fork[7] |= 0x80
	return fork, nil
}
