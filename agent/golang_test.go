package main

import (
	"bytes"
	"encoding/binary"
	"io"
	old "math/rand"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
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
	made := goBlocks(old[:32], 0)
	for block := range 20 {
		n := goReady / 8
		if old[32] == goLast {
			n = goNext
		}
		for i := range n {
			if want, got := binary.LittleEndian.Uint64(made[8*i:]), one.Uint64(); want != got {
				t.Fatalf("number %d of block %d is %x, not %x", i, block, got, want)
			}
		}
		next := goThen(old)
		if old[32] += 4; old[32] > goLast {
			old = append(slices.Clone(made[goNext*8:]), 0)
		}
		made = next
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

// goSourceThen is what a rand.NewSource gives next, by its places and its table.
func goSourceThen(was []byte) (next []byte) {
	w := words(was)
	n := uint64(goTable.n)
	for range 64 {
		w[0], w[1] = (w[0]+n-1)%n, (w[1]+n-1)%n
		w[2+w[1]] += w[2+w[0]]
		next = binary.LittleEndian.AppendUint64(next, w[2+w[1]])
	}
	return
}

func TestGoSource(t *testing.T) {
	const size = 3 * chunk
	whole := (2 + goTable.n) * 8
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
	of := func(source old.Source) []byte { // an interface: its type, and where it is
		return unsafe.Slice((*byte)((*[2]unsafe.Pointer)(unsafe.Pointer(&source))[1]), whole)
	}
	for _, gave := range []int{0, 1, 273, 274, 333, 334, 335, 606, 607, 608, 5000} {
		for _, shift := range []int{0, 8, 16, 24, whole - 8, whole, page} {
			source := old.NewSource(rand.Int64())
			for range gave {
				source.Int63()
			}
			state := of(source)
			p, found := look(state, shift)
			if len(found) != 1 || found[0].kind != kindGoSource || found[0].at != region+uint64(chunk-shift+16) || p.refilling {
				t.Fatalf("after %d numbers, %d before a block's end: %v, %v", gave, shift, found, p.refilling)
			}
			next := goSourceThen(found[0].old)
			if err := p.repair(found[0]); err != nil {
				t.Fatal(err)
			}
			if err := p.repair(found[0]); err != errChanged {
				t.Error("wrote what it did not find: ", err)
			}
			now := slices.Clone(mapped[chunk-shift:][:whole])
			if !bytes.Equal(now[:16], state[:16]) || len(bytes.Trim(mapped[:chunk-shift], "\x00"))+len(bytes.Trim(mapped[chunk-shift+whole:], "\x00")) > 0 {
				t.Error("wrote elsewhere")
			}
			for i := range 64 { // Go's own, as it was, gives what goSourceThen says, and else nothing of it
				if want, got := binary.LittleEndian.Uint64(next[8*i:]), source.(old.Source64).Uint64(); want != got {
					t.Fatalf("number %d after %d is %x, not %x", i, gave, got, want)
				}
			}
			copy(state, now)
			for range 2000 {
				if bytes.Contains(next, binary.LittleEndian.AppendUint64(nil, source.(old.Source64).Uint64())) {
					t.Fatal("gives what it would have given")
				}
			}
		}
	}
	// What is before it may look like the first of its places, and the first like the second.
	for first := range int64(goTable.n) {
		places := []uint64{0, uint64(first), uint64(first+goApart) % uint64(goTable.n)}
		for _, before := range []uint64{0, 1, uint64(goTable.n) - 1, uint64(first+int64(goTable.n)-goApart) % uint64(goTable.n), 1<<64 - 1} {
			places[0] = before
			p, found := look(append(bytesOf(places), fresh(whole-16)...), 64)
			if len(found) != 1 || found[0].at != region+chunk-64+24 || p.refilling {
				t.Fatalf("with its first place at %d, and %d before it: %v, %v", first, int64(before), found, p.refilling)
			}
		}
	}
	for _, c := range []struct {
		what          string
		first, second int64
		found, making bool
	}{
		{"is new", 0, 334, true, false},
		{"has moved the first place", 99, 434, false, true},
		{"has moved the first below 0", -1, 334, false, true},
		{"has moved the second below 0", 272, -1, false, true},
		{"has the second at 0", 273, 0, true, false},
		{"has moved the first, with the second at 0", 272, 0, false, true},
		{"has other places", 100, 100, false, false},
		{"has a place outside", 607, 334, false, false},
	} {
		p, found := look(append(bytesOf([]uint64{uint64(c.first), uint64(c.second)}), fresh(whole-16)...), 64)
		if len(found) == 1 != c.found || p.refilling != c.making {
			t.Errorf("one that %s: %v, %v", c.what, found, p.refilling)
		}
	}
	if p, found := look(append(bytesOf([]uint64{0, 334}), make([]byte, whole-16)...), 64); len(found) > 0 || p.refilling {
		t.Error("took zeros for one")
	}
}

// TestGoLeft puts Go's own there, which has given some of a number's bytes.
func TestGoLeft(t *testing.T) {
	const size = 3 * chunk
	mapped, err := syscall.Mmap(-1, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(mapped)
	self, err := open(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer self.mem.Close()
	region := uint64(uintptr(unsafe.Pointer(&mapped[0])))
	p := &process{pid: os.Getpid(), mem: self.mem, writable: spans{{region, region + size}}, code: self.code, nature: nature{golang: spans{{1, 2}}}}
	look := func(state []uint64, shift int) []target {
		clear(mapped)
		copy(mapped[chunk-shift:], bytesOf(state))
		found, _, err := p.scan()
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	for gave := range 15 {
		for _, shift := range []int{0, 8, 40, 48, page} {
			r := old.New(old.NewSource(rand.Int64()))
			r.Read(make([]byte, gave))
			state := slices.Clone(unsafe.Slice((*uint64)(unsafe.Pointer(r)), 6))
			found := look(state, shift)
			if gave%7 == 0 {
				if len(found) > 0 {
					t.Errorf("after %d bytes nothing is left, and %v was found", gave, found)
				}
				continue
			}
			if len(found) != 1 || found[0].kind != kindGoLeft || found[0].at != region+uint64(chunk-shift+32) {
				t.Fatalf("after %d bytes, %d before a block's end: %v", gave, shift, found)
			}
			if err := p.repair(found[0]); err != nil {
				t.Fatal(err)
			}
			if err := p.repair(found[0]); err != errChanged {
				t.Error("wrote what it did not find: ", err)
			}
			now := words(mapped[chunk-shift:][:48])
			if now[4] == state[4] || now[4] == 0 || now[4]>>goLeft(state[5]) != 0 {
				t.Errorf("%x became %x", state[4], now[4])
			}
			if now[4] = state[4]; !slices.Equal(now, state) {
				t.Error("wrote elsewhere")
			}
		}
	}
	r := old.New(old.NewSource(1))
	r.Read(make([]byte, 3))
	itself := unsafe.Slice((*uint64)(unsafe.Pointer(r)), 6)
	noCode, err := p.words(itself[0], 4)
	if err != nil {
		t.Fatal(err)
	}
	noCode[3] = region
	both := struct { // as many programs have it
		one    io.ReadWriter
		other  io.ReadWriteCloser
		n, all int
	}{os.Stdin, os.Stdin, 5, 1}
	for _, change := range []func(w []uint64){
		func(w []uint64) { w[4] |= 1 << 62 },
		func(w []uint64) { w[5] = 7 },
		func(w []uint64) { w[0] = region },
		func(w []uint64) { w[2] = w[1] },
		func(w []uint64) { w[2] = w[0] },
		func(w []uint64) { w[0], w[2] = w[2], w[0] },
		func(w []uint64) { w[3] += 8 },
		func(w []uint64) { w[0] = uint64(uintptr(unsafe.Pointer(&noCode[0]))) },
		func(w []uint64) { copy(w, unsafe.Slice((*uint64)(unsafe.Pointer(&both)), 6)) },
	} {
		state := slices.Clone(unsafe.Slice((*uint64)(unsafe.Pointer(r)), 6))
		if change(state); len(look(state, 64)) > 0 {
			t.Errorf("%x is none", state)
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
		if makes.to > 0 && (c.whole[makes.from] != 0x90 || int(makes.to) < strings.IndexByte(c.whole, 0xc3)) {
			t.Error("its function is not where it was found: ", makes)
		}
	}
	// This test is a program of Go's itself.
	if l, err := readLibrary("/proc/self/exe", int64(func() int { b, _ := os.ReadFile("/proc/self/exe"); return len(b) }())); err != nil || l.golang.to <= l.golang.from || l.golang.to-l.golang.from > 2048 {
		t.Error("in this test's own program: ", l.golang, err)
	}
}
