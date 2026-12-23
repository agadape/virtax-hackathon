package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// memory is a process whose memory is a file, and what puts words there.
func memory(t *testing.T) (*process, func(at uint64, w ...uint64)) {
	f, err := os.Create(filepath.Join(t.TempDir(), "memory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	f.Truncate(4 << 20)
	return &process{mem: f, writable: spans{{1 << 20, 4 << 20}}}, func(at uint64, w ...uint64) {
		var b []byte
		for _, v := range w {
			b = binary.LittleEndian.AppendUint64(b, v)
		}
		if _, err := f.WriteAt(b, int64(at)); err != nil {
			t.Fatal(err)
		}
	}
}

const aMap = 1<<20 + 1

// putContext writes a context with these variables, and the description that
// has their names, as V8 does. It answers where the first variable is.
func putContext(put func(uint64, ...uint64), names []string, extension bool, positions int) uint64 {
	const context, info, table, texts = 2<<20 + 512, 2<<20 + 8192, 2<<20 + 32768, 3 << 20
	header := []uint64{aMap, 0, info + 1, aMap}
	if extension {
		header = append(header, aMap)
	}
	header[1] = smi(uint64(len(header) - 2 + len(names)))
	put(context, header...)
	about := []uint64{aMap, 3, smi(0), smi(uint64(len(names)))}
	for i := range positions {
		about = append(about, smi(uint64(100+i)))
	}
	var objects []uint64
	for i, name := range names {
		at := uint64(texts + i*128)
		words := []uint64{aMap, uint64(len(name))<<32 | 0xABCDEF03}
		for padded := append([]byte(name), make([]byte, 8)...); len(padded) >= 8; padded = padded[8:] {
			words = append(words, binary.LittleEndian.Uint64(padded))
		}
		put(at, words...)
		objects = append(objects, at+1)
	}
	if len(names) < inlineNames {
		put(info, append(about, objects...)...)
	} else {
		put(info, append(about, table+1)...)
		capacity := uint64(256)
		pairs := make([]uint64, 2*capacity)
		for i := range pairs {
			pairs[i] = aMap // undefined
		}
		for i, object := range objects {
			place := uint64(i) * 37 % capacity
			pairs[2*place], pairs[2*place+1] = object, smi(uint64(i))
		}
		put(table, append([]uint64{aMap, smi(3 + 2*capacity), smi(uint64(len(names))), 0, smi(capacity)}, pairs...)...)
	}
	return context + uint64(len(header))*8
}

func TestVariables(t *testing.T) {
	for _, n := range []int{1, 40, 74, 75, 120} {
		for _, extension := range []bool{false, true} {
			for _, positions := range []int{0, 2} { // until Node 22, and since
				p, put := memory(t)
				var names []string
				for i := range n {
					names = append(names, fmt.Sprintf("variable%d", i))
				}
				first := putContext(put, names, extension, positions)
				for i, name := range names {
					at := first + uint64(i)*8
					if found := p.variables(at, name); len(found) != n || found[name] != at || found[names[n-1]] != first+uint64(n-1)*8 {
						t.Fatal(n, extension, positions, name, len(found))
					}
					if p.variables(at, "another") != nil {
						t.Fatal("found by a wrong name")
					}
				}
			}
		}
	}
}

func TestNodeCaches(t *testing.T) {
	names := []string{"primordials", "randomCache", "randomCacheOffset", "asyncRandomCache", "asyncCacheFillInProgress", "asyncCachePendingTasks", "kBatchSize", "uuidData", "uuidNotBuffered", "uuidBatch"}
	const ints, second, uuids, yes, no = 1<<20 + 4096, 1<<20 + 16384, 1<<20 + 32768, 1<<20 + 65536, 1<<20 + 65600
	for _, how := range []string{"at rest", "busy", "filling"} {
		p, put := memory(t)
		array := func(at, bytes, length uint64) uint64 {
			put(at, aMap, aMap, aMap, aMap, 0, length, length, bytes, 0)
			return at + 1
		}
		old := func(at uint64, n int) []byte { b := fresh(n); p.mem.WriteAt(b, int64(at)); return b }
		oldInts, oldSecond, oldUUIDs := old(ints, intCache), old(second, intCache), old(uuids, uuidCache)
		put(yes, aMap, math.Float64bits(1), aMap, smi(1))
		put(no, aMap, 0, aMap, 0)
		filling := uint64(no + 1)
		p.busy = how == "busy"
		if how == "filling" {
			filling = yes + 1
		}
		first := putContext(put, names, false, 2)
		put(first, aMap, array(3<<20+65536, ints, intCache), smi(600), array(3<<20+65664, second, intCache), filling, aMap, smi(128), array(3<<20+65792, uuids, uuidCache), aMap, smi(7))
		found, err := p.nodeCaches(first + 8)
		if err != nil || len(found) != 2 || found[0].at != first+16 || found[1].at != first+72 {
			t.Fatal(how, found, err)
		}
		for _, target := range found {
			if err := p.repair(target); err != nil {
				t.Fatal(how, err)
			}
		}
		w, _ := p.words(first, 10)
		if w[2] != smi(intCache) || w[9] != 0 {
			t.Errorf("%s: the caches are not said to be used up: %x", how, w)
		}
		same := func(at uint64, was []byte) bool { b, _ := p.read(at, len(was)); return bytes.Equal(b, was) }
		if same(ints, oldInts) != (how == "at rest") || same(second, oldSecond) != (how == "at rest") || same(uuids, oldUUIDs) != (how == "at rest") {
			t.Errorf("%s: the bytes changed, or did not", how)
		}
		put(first+48, smi(64)) // another kBatchSize
		if _, err := p.nodeCaches(first + 8); err == nil {
			t.Error("a module that is not as it was is taken for it")
		}
	}
}

func TestRandom(t *testing.T) {
	for range 1000 {
		if !random(fresh(uuidCache)) || !random(fresh(intCache)) {
			t.Fatal("random bytes are not taken for random")
		}
	}
	if random(make([]byte, uuidCache)) || random(append(fresh(intCache-256), make([]byte, 256)...)) || random(bytes.Repeat([]byte("some words of a program. "), 300)[:intCache]) {
		t.Fatal("other data is taken for random")
	}
}

func TestUnstepUndoesStep(t *testing.T) {
	s0, s1 := uint64(0x9E3779B97F4A7C15), uint64(0xD1B54A32D192ED03)
	for range 10000 {
		n0, n1 := step(s0, s1)
		if unstep(n0, n1) != s0 || n0 != s1 {
			t.Fatalf("%x %x", s0, s1)
		}
		s0, s1 = n0, n1
	}
}

func TestNumberIsBelowOne(t *testing.T) {
	for _, f := range []form{bits52, bits53, sum53} {
		if n := math.Float64frombits(number(math.MaxUint64, 0, f)); !(n < 1) {
			t.Fatal(f, n)
		}
		if number(0, 0, f) != 0 {
			t.Fatal(f)
		}
	}
}

// V8's MathRandom::RefillCache, stopped after it wrote so many numbers.
func refill(s0, s1 uint64, store []uint64, f form, stop int) (uint64, uint64) {
	n0, n1 := s0, s1
	for i := range min(stop, len(store)) {
		n0, n1 = step(n0, n1)
		store[i] = number(n0, n1, f)
	}
	if stop < len(store)+1 {
		return s0, s1 // the state is written last
	}
	return n0, n1
}

func TestFollows(t *testing.T) {
	for _, f := range []form{bits52, bits53, sum53} {
		store := make([]uint64, 64)
		if _, making := follows(0, 0, store); making {
			t.Fatal("an unused generator is not making numbers")
		}
		s0, s1 := refill(3<<50+7, 5<<60+1, store, f, 65)
		if got, making := follows(s0, s1, store); got != f || making {
			t.Fatal(f, got, making)
		}
		for stop := 1; stop <= 64; stop++ {
			half := append([]uint64(nil), store...)
			h0, h1 := refill(s0, s1, half, f, stop)
			if got, making := follows(h0, h1, half); got != f || !making {
				t.Fatal(f, stop, got, making)
			}
			half[stop/2]++
			if got, _ := follows(h0, h1, half); got != 0 {
				t.Fatal("a store that is not the generator's was taken for it")
			}
		}
	}
}

func TestSeeded(t *testing.T) {
	seed := uint64(0x0123456789ABCDEF)
	s0, s1 := seedState(seed)
	for range 1000 {
		s0, s1 = step(s0, s1)
	}
	if !seeded([]uint64{seed, s0, s1}, 2000) {
		t.Fatal("not found after 1000 steps")
	}
	if seeded([]uint64{seed, s0, s1}, 1000) || seeded([]uint64{seed + 1, s0, s1}, 2000) {
		t.Fatal("found what is not there")
	}
}
