package main

import (
	"encoding/binary"
	"math"
	"os"
	"slices"
	"syscall"
	"testing"
	"unsafe"
)

// TestChromium looks for Math.random as Chromium has it, in a cage of the test's own.
func TestChromium(t *testing.T) {
	const space, size = 8 << 30, 4 * chunk
	mapped, err := syscall.Mmap(-1, 0, space, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON|syscall.MAP_NORESERVE)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(mapped)
	first := uint64(uintptr(unsafe.Pointer(&mapped[0])))
	cage := (first + math.MaxUint32) &^ math.MaxUint32
	mapped = mapped[cage-first:][:size]
	mem, err := os.OpenFile("/proc/self/mem", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	small := func(at uint64, w ...uint32) {
		for i, v := range w {
			binary.LittleEndian.PutUint32(mapped[at+uint64(i)*4:], v)
		}
	}
	const context, state, store, isolate, seed = 0x40000, chunk + 0x100, 2*chunk + 0x300, 3 * chunk, 3*chunk + 1<<17
	s0, s1 := pageState(12345)
	for range 100 {
		s0, s1 = step(s0, s1)
	}
	followed, following := numbers(bits53)
	half := slices.Clone(followed)
	for i, w := range func() (w []uint64) { // the first 9 are made already of what comes next
		a, b := binary.LittleEndian.Uint64(following), binary.LittleEndian.Uint64(following[8:])
		for range 9 {
			a, b = step(a, b)
			w = append(w, number(a, b, bits53))
		}
		return
	}() {
		binary.LittleEndian.PutUint64(half[i*8:], w)
	}
	words := func(w ...uint64) []byte { return bytesOf(w) }
	for _, c := range []struct {
		name       string
		long       uint32 // as V8 counts in this version
		left       uint32
		state      []byte
		store      []byte
		form       form
		made, lost bool
	}{
		{"with its numbers", 2, 118, following, followed, bits53, false, false},
		{"with its numbers, in a newer one", 1, 118, following, followed, bits53, false, false},
		{"while it makes them", 2, 0, following, half, 0, true, false},
		{"with other numbers", 2, 118, words(s0, s1), followed, 0, false, false},
		{"without numbers", 1, 0, words(s0, s1), nil, sum53, false, false},
		{"without numbers, and not whole", 1, 0, words(s1, s1), nil, 0, false, true},
		{"before the first number", 1, 0, words(0, 0), nil, 0, false, false},
	} {
		for _, shift := range []uint64{0, 4, 8, 12, page - 8, page - 4} {
			clear(mapped)
			at := context + shift
			small(at, 0x1001, 2*400, 0x2001, 0)
			held := state - shift
			small(at+0x90, c.left, uint32(held)+1, 0x11)
			small(held, 0x989, 16*c.long)
			copy(mapped[held+8:], c.state)
			if c.store != nil {
				small(at+0x98, uint32(store-shift)+1)
				small(store-shift, 0x911, 64*c.long)
				copy(mapped[store-shift+8:], c.store)
			}
			copy(mapped[isolate:], words(cage, 1, 2, 3, cage+seed))
			a, b := seedState(777)
			a, b = step(a, b)
			copy(mapped[seed:], words(777, a, b))
			p := &process{nature: nature{chromium: true}, pid: os.Getpid(), mem: mem, writable: spans{{cage, cage + size}}}
			found, _, err := p.scan()
			if err != nil || p.unseeded || p.refilling != c.lost || (p.making != "") != c.made {
				t.Error(c.name, shift, p.unseeded, p.refilling, p.making, err)
			}
			want := 0
			if c.form != 0 {
				want = 2
			} else if c.made || c.state[0]|c.state[8] == 0 {
				want = 1
			}
			if len(found) != want {
				t.Errorf("%s, %d: found %+v", c.name, shift, found)
				continue
			}
			for _, f := range found {
				if f.kind == kindV8 && (f.form != c.form || f.state != cage+held+8 || f.left != cage+at+0x90) || f.kind == kindSeed && f.at != cage+seed {
					t.Errorf("%s, %d: %+v", c.name, shift, f)
				}
				old, _ := p.words(f.at, 2)
				if err := p.repair(f); err != nil {
					t.Error(c.name, shift, f.kind, err)
				}
				if now, _ := p.words(f.at, 2); slices.Equal(old, now) {
					t.Error(c.name, shift, f.kind, "is as it was")
				}
			}
			if again, _, _ := p.scan(); len(again) != want { // it must prove itself in a copy of the copy
				t.Error(c.name, shift, "does not prove itself after the repair", again)
			}
		}
	}
}
