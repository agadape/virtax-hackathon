package main

import (
	"encoding/binary"
	"slices"
	"testing"
)

func TestUnseeded(t *testing.T) { // of glibc's stdlib/random.c
	begins := []int32{-1726662223, 379960547, 1735697613, 1040273694, 1313901226}
	for i, want := range begins {
		if got := int32(binary.LittleEndian.Uint32(unseeded31[4*i:])); got != want {
			t.Errorf("word %d is %d, not %d", i, got, want)
		}
	}
	if last := int32(binary.LittleEndian.Uint32(unseeded31[120:])); last != -205601318 || len(unseeded31) != 124 {
		t.Error("it ends with ", last)
	}
}

func TestGlibcRandom(t *testing.T) {
	const variables, state, table, other = 1<<20 + 4096, 1<<20 + 4096 + 640, 1<<20 + 4096 + 1028, 2<<20 + 4
	c := cLibrary{glibc: true, variables: span{variables, variables + 4096}}
	for _, w := range []struct {
		what          string
		table         uint64
		words, lag    uint64
		front, rear   uint64
		content       []byte
		found, unsure bool
	}{
		{"never used", table, 31, 3, 3, 0, unseeded31, false, false},
		{"used without a seed", table, 31, 3, 4, 1, unseeded31, true, false},
		{"seeded", table, 31, 3, 3, 0, fresh(124), true, false},
		{"round the end", table, 31, 3, 1, 29, fresh(124), true, false},
		{"with a place of its own", other, 63, 1, 8, 7, fresh(252), true, false},
		{"another struct", table, 31, 3, 5, 1, fresh(124), false, true},
	} {
		p, put := memory(t)
		put(state, w.table+w.front*4, w.table+w.rear*4, w.table, 3|w.words<<32, w.lag, w.table+w.words*4)
		p.mem.WriteAt(w.content, int64(w.table))
		found, sure := p.cRandom(c)
		if (len(found) == 1) != w.found || sure == w.unsure {
			t.Error(w.what, found, sure)
			continue
		}
		if !w.found {
			continue
		}
		if err := p.repair(found[0]); err != nil {
			t.Error(w.what, err)
		}
		now, _ := p.read(w.table, len(w.content)+4)
		if slices.Equal(now[:4], w.content[:4]) || slices.Equal(now[len(w.content)-4:len(w.content)], w.content[len(w.content)-4:]) || now[0]&1 == 0 {
			t.Error(w.what, "was not repaired")
		}
		if binary.LittleEndian.Uint32(now[len(w.content):]) != 0 {
			t.Error(w.what, "wrote behind it")
		}
		if err := p.repair(found[0]); err != errChanged {
			t.Error(w.what, "wrote what it did not find: ", err)
		}
	}
	p, put := memory(t)
	put(variables+80, 0x222211117777, 0x0001000B44443333, 0x5DEECE66D)
	found, _ := p.cRandom(c)
	if len(found) != 1 || found[0].at != variables+80 || p.repair(found[0]) != nil {
		t.Fatal("drand48: ", found)
	}
	if w, _ := p.words(variables+80, 3); w[0]>>48 != 0 || w[0] == 0x222211117777 || w[1] != 0x0001000B44443333 {
		t.Errorf("drand48 became %x", w)
	}
}

func TestMuslRandom(t *testing.T) {
	const code, variables, table = 1 << 20, 2 << 20, 2<<20 + 256
	const pointer, words, front, rear, seed, forty8 = variables + 640, variables + 648, variables + 652, variables + 2048, variables + 2056, variables + 720
	c := cLibrary{random: span{code, code + 200}, rand: span{code + 256, code + 456}, variables: span{variables, variables + 4096}}
	make := func(first, seeded, eight uint64) (*process, func(uint64, ...uint64)) {
		p, put := memory(t)
		putCode(p, code, pointer, words, front, rear)
		putCode(p, code+256, seed)
		put(code+256+100, 6364136223846793005)
		put(table, first, 7, 8, 9)
		put(pointer, table, 31|3<<32)
		put(seed, seeded)
		put(forty8, eight|0xE66D<<48, 0xB0005DEEC)
		return p, put
	}
	p, _ := make(0xC0B18CCF5851F42D, 0, 0)
	if found, sure := p.cRandom(c); len(found) != 0 || !sure {
		t.Error("never used: ", found, sure)
	}
	p, put := make(12345, 678, 9)
	found, sure := p.cRandom(c)
	if len(found) != 3 || !sure {
		t.Fatal("seeded: ", found, sure)
	}
	for _, f := range found {
		if !slices.Contains([]uint64{table, seed, forty8}, f.at) {
			t.Errorf("found something at %x", f.at)
		}
		if err := p.repair(f); err != nil {
			t.Error(err)
		}
	}
	if w, _ := p.words(forty8, 2); w[0]>>48 != 0xE66D || w[0]<<16 == 9<<16 || w[1] != 0xB0005DEEC {
		t.Errorf("drand48 became %x", w)
	}
	put(pointer, 5)
	if _, sure := p.cRandom(c); sure {
		t.Error("it is sure of what is not as it knows it")
	}
}
