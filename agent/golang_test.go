package main

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"os"
	"slices"
	"syscall"
	"testing"
	"unsafe"
)

// goThen is what a generator makes after what it has ready, by its seed and count.
func goThen(old []byte) []byte {
	if count := uint32(old[32]); count < goLast {
		return goBlocks(old[:32], count+4)
	}
	return goBlocks(goBlocks(old[:32], goLast)[goNext*8:], 0)
}

// Go's own must give what goBlocks says, also after it has taken new seeds.
func TestGoBlocks(t *testing.T) {
	old := append(fresh(32), 0)
	one := rand.NewChaCha8([32]byte(old))
	for made := goBlocks(old, 0); len(old) > 0; made = goThen(old) {
		n := goReady / 8
		if old[32] == goLast {
			n = goNext
		}
		for i := range n {
			if want, got := binary.LittleEndian.Uint64(made[8*i:]), one.Uint64(); want != got {
				t.Fatalf("number %d after count %d is %x, not %x", i, old[32], got, want)
			}
		}
		if old[32] += 4; old[32] > goLast {
			if made[0]%16 == 0 { // enough seeds
				return
			}
			old = append(slices.Clone(made[goNext*8:]), 0)
			made = goBlocks(old, 0)
			old[32] = 0
			for i := range goReady / 8 {
				if want, got := binary.LittleEndian.Uint64(made[8*i:]), one.Uint64(); want != got {
					t.Fatalf("number %d of a new seed is %x, not %x", i, got, want)
				}
			}
		}
	}
}

// TestGo puts Go's own generators into memory of the test's own, after they gave out
// some numbers, also between two blocks that are read one after the other.
func TestGo(t *testing.T) {
	const size, whole = 3 * chunk, (goWords + 2) * 8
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
	look := func(state []byte, shift int) (*process, []target) {
		clear(mapped)
		copy(mapped[chunk-shift:], state)
		p := &process{pid: os.Getpid(), mem: mem, writable: spans{{region, region + size}}, nature: nature{golang: spans{{1, 2}}}}
		found, _, err := p.scan()
		if err != nil {
			t.Fatal(err)
		}
		return p, found
	}
	for _, gave := range []int{0, 1, 31, 32, 33, 64, 100, 123, 124, 125, 1000} {
		for _, shift := range []int{0, 8, 248, 256, 288, 296, 304, page} {
			one := rand.NewChaCha8([32]byte(fresh(32)))
			for range gave {
				one.Uint64()
			}
			state := unsafe.Slice((*byte)(unsafe.Pointer(one)), whole)
			p, found := look(state, shift)
			if len(found) != 1 || found[0].kind != kindGo || found[0].at != region+uint64(chunk-shift) {
				t.Fatalf("after %d numbers, %d before a block's end: %v", gave, shift, found)
			}
			if err := p.repair(found[0]); err != nil {
				t.Fatal(err)
			}
			if err := p.repair(found[0]); err != errChanged {
				t.Error("wrote what it did not find: ", err)
			}
			now := slices.Clone(mapped[chunk-shift:][:whole])
			for i := 0; i < goWords*8; i += 8 {
				if bytes.Equal(now[i:i+8], state[i:i+8]) {
					t.Error("has some of what it had")
				}
			}
			if !bytes.Equal(now[goWords*8:], state[goWords*8:]) {
				t.Error("it does not go on where it was")
			}
			if len(bytes.Trim(mapped[:chunk-shift], "\x00"))+len(bytes.Trim(mapped[chunk-shift+whole:], "\x00")) > 0 {
				t.Error("wrote elsewhere")
			}
			// Go's own goes on with it, and with nothing that it would have given.
			again, _, _ := p.scan()
			if len(again) != 1 || again[0].at != found[0].at {
				t.Fatal("is not as Go would leave it: ", again)
			}
			never := append(slices.Clone(state[:goReady]), goThen(found[0].old)...)
			copy(state, now)
			for range 200 {
				if bytes.Contains(never, binary.LittleEndian.AppendUint64(nil, one.Uint64())) {
					t.Fatal("gives what it would have given")
				}
			}
		}
	}

	// While it makes the next numbers it is not as it should be, and that shows.
	for _, c := range []struct {
		what   string
		count  uint32
		change func(w []uint64)
		making bool
	}{
		{"has counted on", 0, func(w []uint64) { w[goWords+1] = 4 }, true},
		{"has counted on to the last", 12, func(w []uint64) { w[goWords+1] = 16 }, true},
		{"has a part of the next seed", 12, func(w []uint64) { w[goWords+1] = 16; w[32] = w[goNext] }, true},
		{"has the next seed", 12, func(w []uint64) { copy(w[32:36], w[goNext:32]); w[goWords+1] = 0 }, true},
		{"is no generator", 0, func(w []uint64) { w[3]++ }, false},
	} {
		seed := fresh(32)
		w := append(words(append(goBlocks(seed, c.count), seed...)), 32<<32|32, uint64(c.count))
		if c.count == goLast {
			w[goWords] = goNext<<32 | goNext
		}
		if c.change(w); true {
			p, found := look(bytesOf(w), 64)
			if len(found) != 0 || p.refilling != c.making {
				t.Errorf("one that %s: %v, %v", c.what, found, p.refilling)
			}
		}
	}
}

func TestGolangIn(t *testing.T) {
	info := func(version string) string {
		return string(goText) + "\x08\x02" + string(make([]byte, 16)) + string(rune(len(version))) + version + "\x00"
	}
	text := string(goText) + " is what such a file has\x00" + info("go1.25.3") + "runtime.mrandinit\x00"
	code := string(append([]byte{1, goBetween, 0x90}, goMakes...)) + "..." + string(goMade) + "\x48\x83\xc4\x10\xc3"
	for _, c := range []struct {
		whole string
		want  []maker
	}{
		{"no program", nil},
		{info("go1.21.13") + "runtime.mrandinit\x00" + code, []maker{{"Go's math/rand", playful}}},
		{info("go1.29") + "runtime.mrandinit\x00" + code, []maker{{"Go's math/rand", playful}}},
		{text, []maker{{"Go's math/rand", playful}}},
		{info("go1.25.3") + code, []maker{{"Go's math/rand", playful}}},
		{text + code, []maker{{"Go 1.25", repaired}}},
		{text + code + "math/rand/v2.NewPCG\x00math/rand/v2.(*PCG).Uint64\x00", []maker{{"Go 1.25", repaired}, {"a generator that it made with rand.NewPCG", playful}}},
		{text + code + "math/rand.NewSourceOf\x00", []maker{{"Go 1.25", repaired}}},
		{text + code + "crypto/internal/boring._Cfunc__goboringcrypto_RAND_bytes\x00", []maker{{"Go's BoringCrypto", secret}, {"Go 1.25", repaired}}},
	} {
		makers, makes := golangIn([]byte(c.whole))
		if !slices.Equal(makers, c.want) {
			t.Errorf("%q: %v", c.whole, makers)
		}
		if makes.to > 0 && (c.whole[makes.from] != 0x90 || c.whole[makes.to-1] != 0xc3 && int(makes.to) <= len(c.whole)) {
			t.Error("its function is not where it was found: ", makes)
		}
	}
	// This test is a program of Go's itself.
	if l, err := readLibrary("/proc/self/exe", int64(func() int { b, _ := os.ReadFile("/proc/self/exe"); return len(b) }())); err != nil || l.golang.to <= l.golang.from || l.golang.to-l.golang.from > 2048 {
		t.Error("in this test's own program: ", l.golang, err)
	}
}
