package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// putArray writes a Uint8Array as Node 20, 24 and 26 have it, and answers what points to it.
func putArray(put func(uint64, ...uint64), how int, at, bytes, length uint64) uint64 {
	put(at, [][]uint64{
		{aMap, aMap, aMap, aMap, 0, length, 0, length, bytes, 0},              // Node 20
		{aMap, aMap, aMap, 0, aMap, 0, 0, length, length, bytes, 0},           // Node 24
		{aMap, aMap, aMap, 0, aMap, 0, 0, length, aMap, bytes, 0, aMap, aMap}, // Node 26
	}[how]...)
	return at + 1
}

func TestPools(t *testing.T) {
	const bytesAt, arrayAt = 1<<20 + 4096, 1<<20 + 65536
	for _, c := range []struct {
		names    []string
		at, used int
		length   uint64
		kind     string
		stranger string
	}{
		{[]string{"crypto", "pool", "poolOffset", "fillPool"}, 1, 2, 2688, "nanoid", ""},
		{[]string{"pool2", "other", "pool", "poolOffset", "pool3", "poolOffset2"}, 4, 5, 672, "nanoid", ""}, // in a bundle, twice
		{[]string{"rnds8Pool$1", "poolPtr$1"}, 0, 1, 256, "uuid", ""},
		{[]string{"IDX", "HEX", "SIZE", "BUFFER"}, 3, 0, 4096, "uid", ""},
		{[]string{"RANDOM_POOL_SIZE", "randomPool", "randomPoolPointer"}, 1, 2, 8192, "ws", ""},
		{[]string{"rnds8Pool", "poolPtr"}, 0, 1, 512, "", "rnds8Pool"}, // not as uuid has it
		{[]string{"r", "n"}, 0, 1, 2688, "", "r"},
		{[]string{"n", "r"}, 1, 0, 2688, "", "r"},
		{[]string{"r", "n"}, 0, 1, 128, "", ""}, // too few to be sure
	} {
		for how := range 3 {
			p, put := memory(t)
			p.mem.WriteAt(fresh(int(c.length)), bytesAt)
			first := putContext(put, c.names, how == 1, how&2)
			for i := range c.names {
				put(first+uint64(i)*8, aMap)
			}
			at, used := first+uint64(c.at)*8, first+uint64(c.used)*8
			put(at, putArray(put, how, arrayAt, bytesAt, c.length))
			put(used, smi(64))
			found, stranger := p.pool(at, c.length)
			if found.kind != c.kind || stranger != c.stranger {
				t.Fatal(c.names, how, found, stranger)
			}
			if c.kind == "" {
				continue
			}
			if found.at != used || p.repair(found) != nil {
				t.Fatal(c.names, how, found)
			}
			if w, _ := p.words(used, 1); w[0] != smi(c.length) {
				t.Fatal(c.names, "not all are said to be used", w)
			}
			put(used, smi(64)) // and under a thread that is at it only the bytes change
			before, _ := p.words(bytesAt, int(c.length/8))
			found.live = true
			if err := p.repair(found); err != nil {
				t.Fatal(err)
			}
			after, _ := p.words(bytesAt, int(c.length/8))
			if w, _ := p.words(used, 1); w[0] != smi(64) {
				t.Fatal(c.names, "the variable changed under a thread", w)
			}
			for i := range before {
				if before[i] == after[i] {
					t.Fatal(c.names, "a value is the old one", i)
				}
			}
			put(used, smi(c.length+1))
			if p.repair(found) == nil {
				t.Fatal(c.names, "written, though it counts more than there are")
			}
			put(used, smi(64))
			p.mem.WriteAt(bytes.Repeat([]byte("words of someone"), int(c.length/16)), bytesAt)
			if found, stranger := p.pool(at, c.length); found.kind != "" || stranger != "" {
				t.Fatal(c.names, "taken for a pool, with what is not random")
			}
		}
	}
}

func TestNanoid(t *testing.T) {
	const text = 1<<20 + 65536
	names := []string{"defaultSize", "charCodes", "alphabetLen", "mask", "pool", "poolOffset", "poolNext"}
	for _, length := range []uint64{21, 336, 5376, mostNanoid} {
		p, put := memory(t)
		first := putContext(put, names, false, 2)
		at := first + 5*8
		counts := func(used, next uint64) { put(at-8, text+1, smi(used), smi(next)) }
		put(text, aMap, length<<32|0xABCDEF03)
		counts(21, min(16*length, mostNanoid))
		found, stranger := p.nanoid(at)
		if found.at != at || stranger != "" || p.repair(found) != nil {
			t.Fatal(length, found, stranger)
		}
		if w, _ := p.words(at-8, 3); w[0] != text+1 || w[1] != smi(length) || w[2] != smi(min(16*length, mostNanoid)) {
			t.Fatal("not all are said to be used", w)
		}
		counts(21, 16)
		if found, _ := p.nanoid(at); found.kind != "" || p.repair(target{kind: kindNanoid, at: at, state: at}) == nil {
			t.Fatal("found by a count that is not nanoid's")
		}
		counts(length+1, min(16*length, mostNanoid))
		if found, _ := p.nanoid(at); found.kind != "" {
			t.Fatal("found, though it counts more than there are")
		}
	}
	p, put := memory(t)
	at := putContext(put, []string{"a", "b", "c"}, false, 2) + 8
	put(text, aMap, 336<<32|0xABCDEF03)
	put(at-8, text+1, smi(42), smi(5376))
	if found, stranger := p.nanoid(at); found.kind != "" || stranger != "a" {
		t.Fatal("one without its names is no reason for a warning: ", found, stranger)
	}
}

func TestSocketIO(t *testing.T) {
	const bytesAt, arrayAt, object, shape, list, texts, yes, no = 1<<20 + 4096, 1<<20 + 65536, 2 << 20, 2<<20 + 4096, 2<<20 + 8192, 3 << 20, 1<<20 + 70000&^7, 1<<20 + 71000&^7
	for head := 2; head <= 5; head++ { // how long the head of a list is differs
		for how := range 3 {
			p, put := memory(t)
			put(yes, aMap, math.Float64bits(1), aMap, smi(1))
			put(no, aMap, 0, aMap, 0)
			name := func(i int, text string) uint64 {
				words := []uint64{aMap, uint64(len(text))<<32 | 0xABCDEF03}
				for padded := append([]byte(text), make([]byte, 8)...); len(padded) >= 8; padded = padded[8:] {
					words = append(words, binary.LittleEndian.Uint64(padded))
				}
				put(texts+uint64(i)*128, words...)
				return texts + uint64(i)*128 + 1
			}
			properties := make([]uint64, head)
			for i, text := range socketIOProperties {
				properties = append(properties, name(i, text), smi(uint64(i)), aMap)
			}
			put(list, properties...)
			put(shape, aMap, 1, 2, aMap, aMap, list+1, aMap, aMap, aMap)
			p.mem.WriteAt(fresh(socketIOBytes), bytesAt)
			array := putArray(put, how, arrayAt, bytesAt, socketIOBytes)
			const at = object + 4*8
			put(object, shape+1, aMap, aMap, smi(12), smi(5), no+1, array)
			found, ok := p.socketIO(at)
			if !ok || found.of != bytesAt || p.repair(found) != nil {
				t.Fatal(head, how, found)
			}
			if w, _ := p.words(at, 1); w[0] != smi(341) {
				t.Fatal("not all are said to be used", w)
			}
			put(at, smi(5))
			before, _ := p.words(bytesAt, socketIOBytes/8)
			found.live = true
			if err := p.repair(found); err != nil {
				t.Fatal(err)
			}
			for i, w := range before {
				if now, _ := p.words(bytesAt+uint64(i)*8, 1); now[0] == w {
					t.Fatal("a value is the old one", i)
				}
			}
			// The first bytes are on their way: there is nothing to write, but a better moment.
			put(object, shape+1, aMap, aMap, smi(1), smi(math.MaxUint32), yes+1, aMap)
			if found, ok := p.socketIO(at); !ok || len(found.bytes) != 0 || p.uses(nil, []target{found}) == "" {
				t.Fatal("bytes that are on their way are not seen", found)
			}
			put(object+5*8, no+1)
			if _, ok := p.socketIO(at); ok {
				t.Fatal("there is nothing")
			}
			put(object, shape+1, aMap, aMap, smi(1), smi(5), no+1, array)
			name(2, "isGeneratingBytez")
			if _, ok := p.socketIO(at); ok {
				t.Fatal("an object with other properties is taken for it")
			}
		}
	}
}
