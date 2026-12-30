package main

import (
	"encoding/binary"
	"os"
	"syscall"
	"testing"
	"unsafe"
)

// TestScan looks for generators in memory of the test's own, wherever they are
// between two blocks that are read one after the other.
func TestScan(t *testing.T) {
	const size, aClass, aName, aPage = 3 * chunk, 64, 256, 2 * chunk
	for _, shift := range []uint64{0, 8, 16, 24, 32, 128, page, overlap} {
		mapped, err := syscall.Mmap(-1, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
		if err != nil {
			t.Fatal(err)
		}
		region := uint64(uintptr(unsafe.Pointer(&mapped[0])))
		put := func(at uint64, w ...uint64) {
			for i, v := range w {
				binary.LittleEndian.PutUint64(mapped[at+uint64(i)*8:], v)
			}
		}
		// A page of V8's begins where its number of bytes is a multiple of 2^18.
		v8 := (region+aPage+page+v8Page-1)&^(v8Page-1) - region
		put(v8+8, region+aClass, region+aClass, region+aClass)
		store, state := numbers(bits53)
		put(v8+4096, region+1, smi(64))
		copy(mapped[v8+4096+16:], store)
		put(v8+8192, region+1, smi(16))
		copy(mapped[v8+8192+16:], state)
		put(v8+16384, smi(7), region+v8+8192+1, region+v8+4096+1)

		put(aClass+24, region+aName)
		copy(mapped[aName:], "random.Random\x00")
		python := chunk - shift
		put(python, 1, region+aClass, 624)
		copy(mapped[python+24:], fresh(624*4))

		openssl := 2*chunk - shift
		put(openssl-96, 0x5000, 0x5100, 0x5200, 0x5300)
		put(openssl, 7, 256, 1<<16, 0, 0, 0, 0, 0, 0, 0, 1.8e9, 3600, 0, 0, 0, 1)

		mem, err := os.Open("/proc/self/mem")
		if err != nil {
			t.Fatal(err)
		}
		p := &process{pid: os.Getpid(), inside: 7, mem: mem, writable: spans{{region, region + size}}, code: spans{{0x5000, 0x6000}}}
		found, read, err := p.scan()
		if err != nil || !p.javascript || len(p.doubts) != 0 {
			t.Error(shift, p.javascript, p.doubts, err)
		}
		where := map[string]uint64{}
		for _, target := range found {
			where[target.kind] = target.of - region
		}
		if len(found) != 3 || where[kindPython] != python || where[kindOpenSSL] != openssl || where[kindV8] != v8+4096+1 {
			t.Errorf("%d before a block's end: found %v, not %d and %d", shift, where, python, openssl)
		}
		if read < 5*page || read > 2*size {
			t.Error("read", read)
		}

		name := chunk - shift
		clear(mapped[name : name+4096])
		put(name, region+1, 11<<32|0xABCD, moduleName[0], moduleName[1])
		p.doubts = nil
		if p.scan(); len(p.doubts) != 1 {
			t.Error(shift, "the name of a module that is being loaded was not seen", p.doubts)
		}
		mem.Close()
		syscall.Munmap(mapped)
	}
}

func TestAbandoned(t *testing.T) {
	for _, c := range []struct {
		threads []thread
		looks   int
		want    bool
	}{
		{[]thread{{id: 1}, {id: 2}}, 5, true},
		{[]thread{{id: 1}, {id: 2}}, 4, false},
		{[]thread{{id: 1}, {id: 2, computing: true}}, 129, false},
	} {
		p := &process{pid: os.Getpid()}
		if p.uses(c.threads, nil); p.abandoned(c.looks) != c.want {
			t.Error(c)
		}
	}
}
