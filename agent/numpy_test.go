package main

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"os"
	"slices"
	"syscall"
	"testing"
	"unsafe"
)

// pcgNext is the state after this one. PCG64 multiplies with two words, and PCG64DXSM
// with one.
func pcgNext(state, add [2]uint64, by [2]uint64) (next [2]uint64) {
	high, low := bits.Mul64(state[0], by[0])
	high += state[1]*by[0] + state[0]*by[1]
	var carry uint64
	next[0], carry = bits.Add64(low, add[0], 0)
	next[1], _ = bits.Add64(high, add[1], carry)
	return
}

var pcgBy = [][2]uint64{{4865540595714422341, 2549297995355413924}, {0xda942042e4dd58b5, 0}}

// numpyLost is how many of numpy's went on with what they had. Only a moment has gone by.
func numpyLost(targets []target) (n int) {
	for _, t := range targets {
		p, err := open(t.pid)
		if err != nil {
			continue
		}
		now, err := p.words(t.at, 2)
		p.mem.Close()
		if err != nil {
			continue
		}
		was := words(t.old)[(t.at-t.state)/8:]
	kinds:
		for _, by := range pcgBy {
			for state, steps := ([2]uint64{was[0], was[1]}), 0; steps < 20000; steps++ {
				if state == [2]uint64{now[0], now[1]} {
					n++
					break kinds
				}
				state = pcgNext(state, [2]uint64{was[2], was[3]}, by)
			}
		}
	}
	return
}

func TestNumpy(t *testing.T) {
	// PCG64 of numpy 2, state 1 and added 3, after one number.
	if got := pcgNext([2]uint64{1, 0}, [2]uint64{3, 0}, pcgBy[0]); got != [2]uint64{4865540595714422344, 2549297995355413924} {
		t.Error("the next state is ", got)
	}
	const size = 2 * chunk
	mapped, err := syscall.Mmap(-1, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(mapped)
	mem, err := os.OpenFile("/proc/self/mem", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	region := uint64(uintptr(unsafe.Pointer(&mapped[0])))
	const pcg, philox = 0x7f0000001000, 0x7f0000011000 // where the code of each would be
	for _, c := range []struct {
		what         string
		code, room   uint64 // whose functions, and how far its state is behind what points to it
		add          uint64
		change       func(w []uint64)
		found, other bool
	}{
		{"a PCG64", pcg, 24, 5, nil, true, false},
		{"one at another address", pcg, 16, 5, nil, true, false},
		{"one that adds an even number", pcg, 24, 4, nil, false, false},
		{"a Philox", philox, 24, 5, nil, false, true},
		{"one with a function of another's", pcg, 24, 5, func(w []uint64) { w[8] = philox }, false, false},
		{"one that goes on elsewhere", pcg, 24, 5, func(w []uint64) { w[13] += 8 }, false, false},
	} {
		for _, start := range []uint64{0, chunk - 32, chunk - 64, chunk - 80, chunk - 128} {
			clear(mapped)
			if c.room == 16 {
				start += 8
			}
			at := region + start
			state := at + 13*8 // as in a BitGenerator of Python's: its head, five words, and what follows
			w := []uint64{1, pcg - 512, pcg - 256, at, at, state, c.code + 16, c.code + 32, c.code + 48, c.code + 16, 0, 0, 0, state + c.room, 7<<32 | 1}
			w = append(w, make([]uint64, c.room/8-2)...)
			w = append(w, append(words(fresh(16)), c.add, 9)...)
			if c.change != nil {
				c.change(w)
			}
			copy(mapped[start:], bytesOf(w))
			// A Generator has the same five words.
			copy(mapped[start+8192:], bytesOf(w[5:10]))
			p := &process{pid: os.Getpid(), mem: mem, writable: spans{{region, region + size}},
				nature: nature{numpy: spans{{pcg, pcg + 4096}, {philox, philox + 4096}}, pcg: spans{{pcg, pcg + 4096}}}}
			found, _, err := p.scan()
			if err != nil || len(found) == 1 != c.found || len(found) > 1 || p.otherNumpy != c.other {
				t.Fatalf("%s, at %d: %v, %v, %v", c.what, start, found, p.otherNumpy, err)
			}
			if !c.found {
				continue
			}
			if found[0].at != state+c.room {
				t.Error(c.what, " is not where it was found")
			}
			before := slices.Clone(mapped[start:][:len(w)*8])
			if err := p.repair(found[0]); err != nil {
				t.Fatal(err)
			}
			if err := p.repair(found[0]); err != errChanged {
				t.Error("wrote what it did not find: ", err)
			}
			now := slices.Clone(mapped[start:][:len(w)*8])
			from := int(state + c.room - at)
			if bytes.Equal(now[from:from+8], before[from:from+8]) || bytes.Equal(now[from+8:from+16], before[from+8:from+16]) || binary.LittleEndian.Uint32(now[14*8+4:]) == 7 {
				t.Error("has some of what it had")
			}
			copy(now[from:], before[from:from+16])
			copy(now[14*8+4:15*8], before[14*8+4:])
			if !bytes.Equal(now, before) {
				t.Error("wrote elsewhere")
			}
		}
	}
}
