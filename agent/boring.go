package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math/bits"
	"slices"
)

// BoringSSL is what Google made of OpenSSL. It is in Chromium, and so in every browser
// that an agent drives, in Envoy, in gRPC and in Bun. It has one generator for each
// thread: AES with a key of 256 bits, as 15 keys that follow from the first two, and a
// counter. It says in no text that it is there. But before it has a seed it needs what
// AES makes of 1, 2 and 3 with a key of zeros, and that is written in its code.
//
// It takes a new seed after a fork of the process, but it does not notice that of a
// machine. On a processor of Intel's it mixes in a number of the processor's each time,
// and there the copies differ by themselves. On others it does not.
const (
	kindBoring = "boringssl"

	aesWords    = 60   // of 4 bytes, for 256 bits
	boringTurns = 4096 // after so many it takes a new seed
)

var (
	boringMask, _ = hex.DecodeString("530f8afbc74536b9a963b4f1c4cb738bcea7403d4d606b6e074ec5d3baf39d18")
	awsText       = []byte("AWS-LC") // Amazon's kind takes a new seed each time
)

// isBoring is whether a file that has no OpenSSL in it has a BoringSSL.
func isBoring(whole []byte) bool {
	return bytes.Contains(whole, boringMask[:16]) && bytes.Contains(whole, boringMask[16:]) && !bytes.Contains(whole, awsText)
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

// aesNext is what comes after the first i of the 60 words of a key.
func aesNext(all []byte, i int) [4]byte {
	t := [4]byte(all[4*i-4:])
	if i%8 == 0 {
		t = [4]byte{aesBox[t[1]] ^ 1<<(i/8-1), aesBox[t[2]], aesBox[t[3]], aesBox[t[0]]}
	} else if i%8 == 4 {
		t = [4]byte{aesBox[t[0]], aesBox[t[1]], aesBox[t[2]], aesBox[t[3]]}
	}
	for j := range t {
		t[j] ^= all[4*(i-8)+j]
	}
	return t
}

// aesKeys are all that follow from a key of 256 bits.
func aesKeys(key []byte) []byte {
	all := slices.Clone(key)
	for i := 8; i < aesWords; i++ {
		next := aesNext(all, i)
		all = append(all, next[:]...)
	}
	return all
}

// boringAt is the generator that has in this word how many rounds it encrypts in. After
// that come the two functions it encrypts with, a counter of 16 random bytes, and how
// often it gave since it was seeded, from 1 on. In newer ones a flag is next. Then come
// the fork it was seeded in, and how often it gave again, from 0 on. What encrypts a
// program's own data also has such a key, but nothing of what follows it. making is
// whether one there was at work: then it is almost so.
func (p *process) boringAt(w []uint64, i int, at uint64) (t target, ok, making bool) {
	const keys = aesWords / 2
	if rounds := uint32(w[i]); rounds != 13 && rounds != 14 || i < keys || i+8 >= len(w) ||
		!p.code.has(w[i+1]) || !p.code.has(w[i+2]) || w[i+5] == 0 || w[i+5] > boringTurns<<8 {
		return
	}
	b := bytesOf(w[i-keys : i])
	follow := 0
	for n := 8; n < aesWords; n++ {
		if next := aesNext(b, n); bytes.Equal(next[:], b[4*n:4*n+4]) {
			follow++
		}
	}
	if follow < aesWords-8 { // it is written from the front to the back
		return t, false, follow > (aesWords-8)/2
	}
	for _, half := range w[i+3 : i+5] { // no address and no small number
		if half < 1<<32 || p.writable.has(half) || p.code.has(half) {
			return
		}
	}
	gave := func(at int) uint64 { return uint64(uint32(w[i+at])) + 1 }
	if gave(7) != w[i+5] && gave(8) != w[i+5] {
		return t, false, gave(7)+1 == w[i+5] || gave(8)+1 == w[i+5] || w[i+5] == 1
	}
	from := at - keys*8
	return target{kind: kindBoring, pid: p.pid, at: from, of: from, old: bytesOf(w[i-keys : i+5])}, true, false
}

// freshBoring is another key, and another counter.
func (p *process) freshBoring(t target) ([]byte, error) {
	if now, err := p.read(t.at, len(t.old)); err != nil || !bytes.Equal(now, t.old) {
		return nil, errChanged
	}
	b := append(aesKeys(fresh(32)), t.old[aesWords*4:len(t.old)-16]...)
	b = append(b, fresh(16)...)
	binary.LittleEndian.PutUint64(b[len(b)-16:], binary.LittleEndian.Uint64(b[len(b)-16:])|1<<62) // it must not look like an address
	binary.LittleEndian.PutUint64(b[len(b)-8:], binary.LittleEndian.Uint64(b[len(b)-8:])|1<<62)
	return b, nil
}
