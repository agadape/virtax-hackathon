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
					context, found := p.variables(at, name)
					if len(found) != n || found[name] != at || found[names[n-1]] != first+uint64(n-1)*8 || !p.holds(context+1, at) {
						t.Fatal(n, extension, positions, name, len(found))
					}
					if _, found := p.variables(at, "another"); found != nil {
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
	for i, how := range []string{"Node 20", "Node 24", "Node 26"} {
		p, put := memory(t)
		array := func(at, bytes, length uint64) uint64 {
			put(at, [][]uint64{
				{aMap, aMap, aMap, aMap, 0, length, 0, length, bytes, 0},              // Node 20
				{aMap, aMap, aMap, 0, aMap, 0, 0, length, length, bytes, 0},           // Node 24
				{aMap, aMap, aMap, 0, aMap, 0, 0, length, aMap, bytes, 0, aMap, aMap}, // Node 26
			}[i]...)
			return at + 1
		}
		put(yes, aMap, math.Float64bits(1), aMap, smi(1))
		put(no, aMap, 0, aMap, 0)
		p.mem.WriteAt(fresh(intCache), ints) // and nothing in the second
		p.mem.WriteAt(fresh(16*uuidBatch), uuids)
		first := putContext(put, names, false, 2)
		put(first, aMap, array(3<<20+65536, ints, intCache), smi(600), array(3<<20+65664, second, intCache), no+1, aMap, smi(128), array(3<<20+65792, uuids, 16*uuidBatch), aMap, smi(7))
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
		// Under a thread that is using them the variables stay and the bytes change, but
		// for the time that the last UUID begins with when it is of version 7.
		put(first+16, smi(600))
		put(first+72, smi(7))
		oldInts, _ := p.words(ints, intCache/8)
		oldUUIDs, _ := p.words(uuids, 2*uuidBatch)
		for _, target := range found {
			target.live = true
			if err := p.repair(target); err != nil {
				t.Fatal(how, err)
			}
		}
		if w, _ := p.words(first, 10); w[2] != smi(600) || w[9] != smi(7) {
			t.Errorf("%s: the variables changed under a thread: %x", how, w)
		}
		newInts, _ := p.words(ints, intCache/8)
		newUUIDs, _ := p.words(uuids, 2*uuidBatch)
		if newUUIDs[14]<<16 != oldUUIDs[14]<<16 {
			t.Error(how, "the time in the last UUID changed")
		}
		for i, old := range append(oldInts, oldUUIDs...) {
			if old == append(newInts, newUUIDs...)[i] {
				t.Fatal(how, "a value is the old one", i)
			}
		}
		// What is not random is not written, for it may be someone else's.
		for i, c := range []struct {
			at     int64
			bytes  []byte
			caches int
		}{
			{second, nil, 1},
			{second, fresh(intCache), 2},
			{ints, bytes.Repeat([]byte("someone else's "), 200), 1},
			{second + 800, binary.LittleEndian.AppendUint64(nil, 1<<20+64), 0},
		} {
			p.mem.WriteAt(c.bytes, c.at)
			if found, err := p.nodeCaches(first + 8); err != nil || len(found[0].bytes) != c.caches {
				t.Error(how, i, found, err)
			}
		}
		put(first+48, smi(64)) // another kBatchSize
		if _, err := p.nodeCaches(first + 8); err == nil {
			t.Error("a module that is not as it was is taken for it")
		}
	}
}

func TestIsolateGenerators(t *testing.T) {
	for where := range 3 { // a page names its heap in one way in Node 20, in 22, and since 24
		p, put := memory(t)
		pages := map[uint64]bool{}
		isolate := func(i uint64, holds uint64) {
			page, heap, about := 1<<20+i*v8Page, 2<<20+i<<16, 3<<20+4096+i*128
			switch where {
			case 0:
				put(page+16, heap)
			case 1:
				put(page+24, heap)
			case 2:
				put(page+8, about)
				put(about+64, heap)
			}
			put(heap+0x9000, holds)
			pages[page] = true
		}
		const young, old, other = 3 << 20, 3<<20 + 64, 3<<20 + 128
		put(young, [][]uint64{after(3, 0, 100), small(0), small(1)}[where]...)
		put(old, after(4, 1000, 100)...)
		put(other, 3<<20, aMap, 5)
		isolate(0, young)
		isolate(1, old)
		isolate(2, 0)     // it has ended
		isolate(3, other) // it has ended, and its memory has a new use
		found, ended, sure := p.isolateGenerators(pages)
		if len(found) != 2 || !sure || found[0].at+found[1].at != young+old {
			t.Fatal(where, found, sure)
		}
		for i, has := range []bool{false, false, true, true} {
			if ended[1<<20+uint64(i)*v8Page] != has {
				t.Fatal(where, "of which isolates have ended", i, ended)
			}
		}
		for _, target := range found {
			if err := p.repair(target); err != nil {
				t.Fatal(err)
			}
			if w, _ := p.words(target.at, 3); w[0] == target.was[0] || !seeds(w, false) {
				t.Fatal("it is not a fresh generator", w)
			}
			if p.repair(target) == nil {
				t.Fatal("it is written though it is not what was found")
			}
		}
		// One that is being born has no context yet, and many a page is not V8's.
		put(3<<20+192, after(5, 0, 3)...)
		isolate(4, 3<<20+192)
		isolate(5, 0)
		pages[1<<20+4*v8Page], pages[1<<20+5*v8Page] = false, false
		put(1<<20+5*v8Page, 3<<20+300<<10, 3<<20+300<<10, 3<<20+300<<10, 3<<20+300<<10)
		if found, _, sure = p.isolateGenerators(pages); len(found) != 3 || !sure {
			t.Fatal(where, "with one that is being born", found, sure)
		}
		first := map[uint64]bool{1<<20 + 4*v8Page: false, 1<<20 + 5*v8Page: false}
		if found, _, _ = p.isolateGenerators(first); len(found) != 1 || found[0].at != 3<<20+192 {
			t.Fatal(where, "the first of a process", found)
		}
		put(other, 1<<60, 1<<61, 1<<62) // it may be a generator, and nothing proves it
		if found, _, sure = p.isolateGenerators(pages); len(found) != 3 || sure {
			t.Fatal(where, found, sure)
		}
	}
}
