package main

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"os"
	"slices"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// newTwister is a table that a seed makes.
func newTwister(t twister, seed uint64) []uint64 {
	mask := ^uint64(0) >> (64 - t.bits)
	x := []uint64{seed & mask}
	for i := 1; i < t.n; i++ {
		x = append(x, (t.seed*(x[i-1]^x[i-1]>>(t.bits-2))+uint64(i))&mask)
	}
	return x
}

// anew makes the first words of the next table, as many as it is told.
func (t twister) anew(x []uint64, first int) {
	mask := ^uint64(0) >> (64 - t.bits)
	for i := range first {
		x[i] = (x[(i+t.further)%t.n] ^ t.turned(x[i]&^lowBits|x[(i+1)%t.n]&lowBits)) & mask
	}
}

// lie is how the table lies in memory.
func (t twister) lie(x []uint64) (b []byte) {
	for _, v := range x {
		if t.room == 4 {
			b = binary.LittleEndian.AppendUint32(b, uint32(v))
		} else {
			b = binary.LittleEndian.AppendUint64(b, v)
		}
	}
	return
}

// twistersLost is how many have the table that they had, or the one after it.
func twistersLost(tables []target) (n int) {
	time.Sleep(300 * time.Microsecond)
	for _, t := range tables {
		p, err := open(t.pid)
		if err != nil {
			continue
		}
		then := make([]uint64, t.twister.n)
		for i := range then {
			then[i] = t.twister.word(words(t.old), i)
		}
		t.twister.anew(then, t.twister.n)
		now, err := p.read(t.at, len(t.old))
		for _, never := range [][]byte{t.old, t.twister.lie(then)} {
			for _, at := range []int{0, 1024, len(never) - 32} { // it may be making another right now
				if err == nil && bytes.Equal(now[at:at+16], never[at:at+16]) {
					n++
					break
				}
			}
		}
		p.mem.Close()
	}
	return
}

// What C++ says that the ten thousandth of a new one must be.
func TestTwisterNumbers(t *testing.T) {
	for _, c := range []struct {
		kind twister
		want uint64
	}{{twister32, 4123659995}, {twister64, 9981545732273789042}} {
		x := newTwister(c.kind, 5489)
		for n := 0; n < 10000; n += c.kind.n {
			c.kind.anew(x, c.kind.n)
		}
		y := x[(10000-1)%c.kind.n]
		if c.kind.bits == 32 {
			y ^= y >> 11
			y ^= y << 7 & 0x9D2C5680
			y ^= y << 15 & 0xEFC60000
			y ^= y >> 18
		} else {
			y ^= y >> 29 & 0x5555555555555555
			y ^= y << 17 & 0x71D67FFFEDA60000
			y ^= y << 37 & 0xFFF7EEE000000000
			y ^= y >> 43
		}
		if y != c.want {
			t.Errorf("the ten thousandth is %d, not %d", y, c.want)
		}
	}
}

// TestTwister puts them into memory of the test's own as each language does, also
// between two blocks that are read one after the other.
func TestTwister(t *testing.T) {
	const size = 3 * chunk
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
	number := func(n ...uint64) []byte { return bytesOf(n) }
	used := func(kind twister, times int) []uint64 {
		x := newTwister(kind, rand.Uint64())
		for range times {
			kind.anew(x, kind.n)
		}
		return x
	}
	half := func(kind twister, first int) []uint64 {
		x := used(kind, 2)
		kind.anew(x, first)
		return x
	}
	behind := func(kind twister, x []uint64, given uint64) func(uint64) ([]byte, int) {
		return func(uint64) ([]byte, int) { return append(kind.lie(x), number(given, 1<<47+8)...), 0 }
	}
	// As Ruby has it, or PHP until 8.1, which has a word more and a flag.
	pointed := func(x []uint64, left, plus, flag uint64) func(uint64) ([]byte, int) {
		return func(at uint64) ([]byte, int) {
			return append(append(twister32.lie(x), make([]byte, 8*flag)...), number(at+(624+plus-left)*4, left|flag<<32)...), 0
		}
	}
	byArray := used(twister32, 1)
	byArray[0] = 1 << 31
	zeros := make([]uint64, 624)
	random := make([]uint64, 624)
	for i := range random {
		random[i] = rand.Uint64()
	}
	for _, c := range []struct {
		what          string
		make          func(at uint64) ([]byte, int) // and where in it the table begins
		found, making bool
	}{
		{"mt19937_64", behind(twister64, used(twister64, 3), 17), true, false},
		{"mt19937_64, all given out", behind(twister64, used(twister64, 1), 312), true, false},
		{"mt19937_64 that gave nothing yet", behind(twister64, used(twister64, 0), 312), true, false},
		{"mt19937_64 that is making its first new word", behind(twister64, half(twister64, 1), 312), false, true},
		{"mt19937_64 that is making new words", behind(twister64, half(twister64, 200), 312), false, true},
		{"mt19937 with glibc", behind(twisterC, used(twisterC, 1), 624), true, false},
		{"mt19937 with glibc that gave nothing yet", behind(twisterC, used(twisterC, 0), 624), true, false},
		{"mt19937 with glibc that is making new words", behind(twisterC, half(twisterC, 500), 624), false, true},
		{"mt19937 with musl, and numpy", behind(twister32, used(twister32, 2), 1), true, false},
		{"numpy that is making new words", behind(twister32, half(twister32, 226), 624), false, true},
		{"numpy with more than one number for a seed", behind(twister32, byArray, 624), true, false},
		{"Ruby", pointed(used(twister32, 2), 100, 1, 0), true, false},
		{"Ruby that gave nothing yet", pointed(byArray, 1, 1, 0), true, false},
		{"Ruby that is making new words", pointed(half(twister32, 300), 624, 0, 0), false, true},
		{"Ruby that is making new words and still points to the end", pointed(half(twister32, 300), 624, 624, 0), false, true},
		{"Ruby that made new words and still points to the end", pointed(used(twister32, 2), 624, 624, 0), true, false},
		{"Ruby with a pointer to itself behind", func(at uint64) ([]byte, int) {
			b, _ := pointed(used(twister32, 2), 100, 1, 0)(at)
			return append(b, number(at+314*8, 0)...), 0
		}, true, false},
		{"PHP 8.1", pointed(used(twister32, 2), 100, 0, 1), true, false},
		{"PHP 8.1, all given out", pointed(used(twister32, 2), 0, 0, 1), true, false},
		{"PHP 8.4", func(uint64) ([]byte, int) { return append(number(200), twister32.lie(used(twister32, 1))...), 8 }, true, false},
		{"another count", behind(twister64, used(twister64, 3), 313), false, false},
		{"zeros", behind(twister64, zeros[:312], 17), false, false},
		{"zeros of 32 bits", behind(twister32, zeros, 624), false, false},
		{"random words", behind(twister64, random[:312], 312), false, false},
		{"a pointer elsewhere", func(at uint64) ([]byte, int) { return append(bytesOf(random[:312]), number(at+8, 100)...), 0 }, false, false},
	} {
		for _, shift := range []int{0, 8, 312 * 8, 313 * 8, 314 * 8, 624 * 8, 625 * 8, page} {
			clear(mapped)
			start := chunk - shift
			whole, begins := c.make(region + uint64(start))
			copy(mapped[start:], whole)
			p := &process{pid: os.Getpid(), mem: mem, writable: spans{{region, region + size}}, twister: true}
			found, _, err := p.scan()
			if err != nil || len(found) > 1 || len(found) == 1 != c.found || p.refilling != c.making {
				t.Errorf("%s, %d before a block's end: %d found, %v, %v", c.what, shift, len(found), p.refilling, err)
				continue
			}
			if !c.found {
				continue
			}
			one := found[0]
			if one.at != region+uint64(start+begins) {
				t.Errorf("%s was found %d bytes off", c.what, int64(one.at-region)-int64(start+begins))
			}
			if err := p.repair(one); err != nil {
				t.Fatal(c.what, err)
			}
			now := slices.Clone(mapped[start:][:len(whole)])
			table := now[begins:][:len(one.old)]
			for i := 0; i < len(table); i += one.twister.room {
				if bytes.Equal(table[i:][:one.twister.bits/8], one.old[i:][:one.twister.bits/8]) && one.twister.bits == 64 || one.twister.room > one.twister.bits/8 && binary.LittleEndian.Uint32(table[i+4:]) != 0 {
					t.Fatal(c.what, "has some of its old table, or is out of its room")
				}
			}
			copy(now[begins:], one.old)
			if !bytes.Equal(now, whole) || len(bytes.Trim(mapped[:start], "\x00"))+len(bytes.Trim(mapped[start+len(whole):], "\x00")) > 0 {
				t.Error(c.what, "wrote elsewhere")
			}
			again, _, _ := p.scan()
			if len(again) != 1 || again[0].at != one.at || again[0].twister != one.twister {
				t.Error(c.what, "is not as it would leave it: ", again)
			}
			if err := p.repair(one); err != errChanged {
				t.Error(c.what, "wrote what it did not find: ", err)
			}
		}
	}
}
