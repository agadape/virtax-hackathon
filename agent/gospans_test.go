package main

import (
	old "math/rand"
	"math/rand/v2"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"testing"
	"unsafe"
)

// TestGoSpans asks what the runtime of this very program wrote of its memory.
func TestGoSpans(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1)) // so that nothing is given up meanwhile
	self, err := open(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer self.mem.Close()
	sources := make([]old.Source, 500)
	for i := range sources {
		sources[i] = old.NewSource(int64(i))
	}
	if self, err = open(os.Getpid()); err != nil { // now that it has all of its memory
		t.Fatal(err)
	}
	defer self.mem.Close()
	var mu sync.Mutex
	var all goSpans
	if _, err := self.each(self.writable, func(b block) {
		for i := range b.words[:b.fresh] {
			if i+goSpanWords <= len(b.words) {
				if s, ok := goSpanAt(b.words[i:]); ok {
					mu.Lock()
					all = append(all, s)
					mu.Unlock()
				}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	all = all.sorted()
	stacks := 0
	for _, s := range all {
		if s.each == 0 {
			stacks++
		}
	}
	if stacks == 0 {
		t.Error("found no stack")
	}
	const long, room = 16 + 607*8, 5376 // which the runtime takes for something so long
	for i := range sources {
		at := uint64(uintptr((*[2]unsafe.Pointer)(unsafe.Pointer(&sources[i]))[1]))
		known := false
		for _, s := range all {
			known = known || s.from <= at && at < s.to && s.each == room
		}
		if !known {
			t.Fatalf("does not know of number %d, at %x", i, at)
		}
		if all.apart(span{at, at + long}) {
			t.Fatalf("number %d, at %x, is not one thing", i, at)
		}
		if !all.apart(span{at + room - 8, at + room + 8}) || !all.apart(span{at - 8, at + 8}) {
			t.Fatalf("number %d, at %x, is one with what is beside it", i, at)
		}
	}
	runtime.KeepAlive(sources)
}

// TestGivenUp puts tables there of which a part is something else by now.
func TestGivenUp(t *testing.T) {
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
	begin := (region + goPage - 1) &^ (goPage - 1) // of the first part of Go's memory here
	p := &process{pid: os.Getpid(), mem: mem, writable: spans{{region, region + size}}, code: spans{{1 << 46, 1<<46 + 1<<20}}, nature: nature{golang: spans{{1, 2}}}, twister: true}
	put := func(at uint64, w ...uint64) { copy(mapped[at-region:], bytesOf(w)) }
	found := func() []target {
		p.refilling = false
		all, _, err := p.scan()
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	source := func(at uint64, first int64) {
		put(at, uint64(first), 334)
		copy(mapped[at+16-region:], fresh(607*8))
	}
	twist := func(kind twister, at uint64) {
		x := newTwister(kind, rand.Uint64())
		kind.anew(x, kind.n)
		copy(mapped[at-region:], kind.lie(x))
		put(at+uint64(kind.length())*8, uint64(kind.n))
	}
	tables := map[string]func(at uint64){
		"rand.NewSource":   func(at uint64) { source(at, 0) },
		"mt19937_64":       func(at uint64) { twist(twister64, at) },
		"mt19937":          func(at uint64) { twist(twister32, at) },
		"mt19937 of glibc": func(at uint64) { twist(twisterC, at) },
	}
	for name, table := range tables {
		at := begin + 5*page + 64
		clear(mapped)
		if table(at); len(found()) != 1 {
			t.Fatalf("%s: found %v", name, found())
		}
		for what, v := range map[string]uint64{"nothing": 0, "a number": 607, "where something is": region + 4096, "where some code is": 1<<46 + 64} {
			if name == "mt19937 of glibc" && what == "a number" {
				continue // which it may well give
			}
			for _, word := range []uint64{40, 200, 300} {
				clear(mapped)
				table(at)
				if put(at+word*8, v); len(found()) > 0 || p.refilling {
					t.Errorf("%s with %s in its word %d was taken", name, what, word)
				}
			}
		}
	}
	// One that was given up, and later another where its end was.
	for _, before := range []uint64{64, 2816, 4800} {
		clear(mapped)
		source(begin+goPage-before, 0)
		source(begin+goPage, 0)
		if all := found(); len(all) != 1 || all[0].at != begin+goPage+16 {
			t.Errorf("one %d bytes before another: %v", before, all)
		}
	}
	// What the runtime says of two parts beside each other.
	tell := func(record, from, each, count, state uint64) {
		put(record, from, 2, 0, count<<16, 0, 0, 0, 0, 0, state<<24, each, from+2*goPage)
	}
	for _, c := range []struct {
		what         string
		at           uint64
		each, count  uint64 // in the second part
		state        uint64
		first, taken bool // whether the first is used, and whether it must be taken
	}{
		{"alone, where the runtime knows nothing", 2*goPage - 2816, 0, 0, 0, false, true},
		{"in one thing", 2 * goPage, 5376, 3, goInUse, true, true},
		{"in one long thing", 2*goPage + 1024, 2 * goPage, 1, goInUse, true, true},
		{"on a stack", 2*goPage + 1024, 0, 0, goIsStack, true, true},
		{"in two things", 2*goPage + 512, 5376, 3, goInUse, true, false},
		{"in many things", 2*goPage + 512, 64, 256, goInUse, true, false},
		{"in what is unused and a thing", 2*goPage - 2816, 512, 32, goInUse, false, false},
		{"in what is unused and a stack", 2*goPage - 2816, 0, 0, goIsStack, false, false},
		{"in things of two parts", 2*goPage - 2816, 5376, 3, goInUse, true, false},
	} {
		for _, first := range []int64{0, 272} { // the second is in the middle of a step
			clear(mapped)
			source(begin+c.at, first)
			if first != 0 {
				put(begin+c.at+8, 0)
			}
			record := begin + 64*goPage
			if c.first {
				tell(record, begin, 5376, 3, goInUse)
			}
			tell(record+160, begin+2*goPage, c.each, c.count, c.state)
			if all := found(); len(all) == 1 != (c.taken && first == 0) || p.refilling != (c.taken && first != 0) {
				t.Errorf("one %s, first place %d: %v, %v", c.what, first, all, p.refilling)
			}
		}
	}
}
