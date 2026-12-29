package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// What rand's own tests say that ChaCha12 makes of a key of zeros.
func TestRustBlocks(t *testing.T) {
	b := rustBlocks(make([]byte, 32), 4, 12)
	if got := hex.EncodeToString(b[:16]); len(b) != rustReady || got != "9bf49a6a0755f953811fce125f2683d5" {
		t.Error(len(b), got)
	}
}

func words(b []byte) (w []uint64) {
	for ; len(b) >= 8; b = b[8:] {
		w = append(w, binary.LittleEndian.Uint64(b))
	}
	return
}

// TestRust puts generators into memory of the test's own as each version of rand
// and of the compiler does, also between two blocks that are read one after the other.
func TestRust(t *testing.T) {
	const size = 3 * chunk
	key := fresh(32)
	key[3], key[9] = 200, 201 // no text
	used := func(count uint64, rounds int) []byte { return rustBlocks(key, count, rounds) }
	given := func(b []byte, n byte) []byte { return append([]byte{n, 0, 0, 0}, b[4:]...) }
	number := func(n ...uint64) []byte { return bytesOf(n) }
	name := number(chacha0, chacha1)
	nothing := make([]byte, rustReady)
	for _, c := range []struct {
		what  string
		parts [][]byte
		found bool
	}{
		{"a thread's of 0.9", [][]byte{used(8, 12), key, number(8, 0, 1<<16, 1<<16-512, 17)}, true},
		{"a thread's of 0.8", [][]byte{used(1024, 12), key, number(1024, 0, 1<<16, 0, 0, 0, 64)}, true},
		{"a thread's of 0.7", [][]byte{used(4, 20), key, number(4, 0, 1<<16, 1<<16-256, 0, 0, 3)}, true},
		{"a thread's of an old compiler", [][]byte{key, number(12, 0, 1<<16, 1<<16-768, 0, 0, 40), used(12, 12), number(0)}, true},
		{"a thread's that gave nothing yet", [][]byte{nothing, key, number(0, 0, 1<<16, 1<<16, 64)}, true},
		{"StdRng 0.9", [][]byte{used(400000, 12), key, number(400000, 0, 17, 0)}, true},
		{"StdRng 0.8 of an old compiler", [][]byte{key, number(12, 0, 40), used(12, 12), number(0)}, true},
		{"StdRng 0.9 that gave nothing yet", [][]byte{nothing, key, number(0, 0, 64, 0)}, true},
		{"StdRng 0.8 that gave nothing yet, of an old compiler", [][]byte{key, number(0, 0, 64), nothing, number(0)}, true},
		{"StdRng 0.8 that gave nothing yet", [][]byte{number(1<<47+9, 1<<47+13), nothing, number(64, 1<<47+5), key, number(0, 0, 9)}, true},
		{"ChaCha8Rng", [][]byte{used(8, 8), key, number(8, 0, 1, 0)}, true},
		{"0.10", [][]byte{given(used(8, 12), 9), name, key, number(8, 0)}, true},
		{"0.10, before it has counted what it gives out", [][]byte{used(8, 12), name, key, number(8, 0)}, true},
		{"0.10 between two words", [][]byte{{1, 0, 0, 0}, given(used(8, 12), 64), name, key, number(8, 0), {1, 0, 0, 0}}, true},
		{"0.10 in another order", [][]byte{name, key, number(8, 0), given(used(8, 20), 5)}, true},
		{"0.10 that gave nothing yet", [][]byte{given(nothing, 64), name, key, number(0, 0)}, true},
		{"what is left of a key", [][]byte{nothing, name, key, number(0, 0)}, false},
		{"another's ChaCha", [][]byte{fresh(rustReady), name, key, number(8, 0)}, false},
		{"another count", [][]byte{used(8, 12), key, number(12, 0, 17, 0)}, false},
		{"half of its blocks", [][]byte{used(8, 12)[:128], fresh(128), key, number(8, 0, 17, 0)}, false},
		{"a text", [][]byte{nothing, []byte("abcdefghijklmnopqrstuvwxyz012345"), number(0, 0, 64, 0)}, false},
	} {
		for _, shift := range []uint64{0, 16, 48, 256, 272, 304, 320, 384, page} {
			mapped, err := syscall.Mmap(-1, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
			if err != nil {
				t.Fatal(err)
			}
			region := uint64(uintptr(unsafe.Pointer(&mapped[0])))
			whole := bytes.Join(c.parts, nil)
			at := chunk - shift
			copy(mapped[at:], whole)
			mem, err := os.OpenFile("/proc/self/mem", os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			p := &process{pid: os.Getpid(), mem: mem, writable: spans{{region, region + size}}, nature: nature{rust: true}}
			found, _, err := p.scan()
			if err != nil || len(found) != 0 != c.found || len(found) > 1 {
				t.Errorf("%s, %d before a block's end: %d found, %v", c.what, shift, len(found), err)
			} else if c.found {
				if err := p.repair(found[0]); err != nil {
					t.Error(c.what, err)
				}
				now := slices.Clone(mapped[at:][:len(whole)])
				if bytes.Contains(now, key[:8]) || bytes.Contains(now, key[24:]) {
					t.Error(c.what, "has a part of its old key")
				}
				for i := 0; found[0].rust.ready != 0 && i < rustReady; i += 8 {
					ready := found[0].rust.ready - region - uint64(at)
					if i > 0 && bytes.Equal(now[ready:][i:i+8], whole[ready:][i:i+8]) {
						t.Error(c.what, "has some of its old blocks")
					}
				}
				for i := range now { // all else is as it was
					here := region + at + uint64(i)
					of := slices.ContainsFunc(found[0].bytes, func(s span) bool { return s.has(here) })
					first := found[0].rust.inFirst && here-found[0].rust.ready < 4 && binary.LittleEndian.Uint32(whole[i&^3:]) <= 64
					if (!of || first) && now[i] != whole[i] {
						t.Fatal(c.what, "wrote elsewhere, at ", i)
					}
				}
				again, _, _ := p.scan()
				if len(again) != 1 || again[0].at != found[0].at || again[0].rust != found[0].rust {
					t.Error(c.what, "is not as rand would leave it: ", again)
				}
				if err := p.repair(found[0]); err != errChanged {
					t.Error(c.what, "wrote what it did not find: ", err)
				}
			}
			mem.Close()
			syscall.Munmap(mapped)
		}
	}
}

func TestReseeds(t *testing.T) {
	p, put := memory(t)
	const at = 2<<20 + 256
	one := target{kind: kindRust, at: at, rust: rustState{ready: at - rustReady}}
	for _, c := range []struct {
		count, stack uint64
		want         bool
	}{{1024, at - rustReady - 16, true}, {1024, at + 8, true}, {1024, at + 4096, false}, {1020, at, false}, {0, at, false}} {
		put(at+32, c.count)
		if got := p.reseeds(one, []uint64{7, c.stack, 0}); got != c.want {
			t.Error(c, got)
		}
	}
}

func TestMixers(t *testing.T) {
	for _, c := range []struct {
		code []byte
		want byte
	}{
		{[]byte{0x72, 0xF1, 12}, 12}, {[]byte{0x72, 0xD3, 20}, 12}, {[]byte{0x72, 0xD0, 25}, 7}, {[]byte{0x72, 0xF7, 7}, 7},
		{[]byte{0x72, 0xCA, 12}, 12}, {[]byte{0xC1, 0xC2, 7}, 7}, {[]byte{0xC1, 0xCA, 25}, 7}, {[]byte{0xC1, 0xE0, 12}, 0},
	} {
		if got := turns(c.code); got != c.want {
			t.Errorf("% x turns by %d", c.code, got)
		}
	}
	files, _ := filepath.Glob("/usr/lib/*/libcrypto.so.3")
	if len(files) == 0 {
		t.Skip("there is no OpenSSL here")
	}
	whole, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, code, _ := exported(whole)
	found, all := mixers(whole), uint64(0)
	for _, s := range found {
		all += s.to - s.from
	}
	if len(found) == 0 || all > code[0].size/20 {
		t.Errorf("of %d bytes of code %d in %d parts are taken for ChaCha", code[0].size, all, len(found))
	}
	if len(mixers([]byte("no program"))) != 0 {
		t.Error("found a function in no program")
	}
}

// running is a program that writes all it gets from Rust's or Go's generators into rings in
// its memory, and what those would have given had nobody repaired them.
type running struct {
	pid   int
	rings map[uint64]uint64 // and where each is written next
	never [][]byte
}

func rustRunning(held map[int][]target) (all []running, missing int) {
	for pid, targets := range held {
		told, err := os.ReadFile(fmt.Sprintf("/proc/%d/root/tmp/rings", pid))
		p, _ := open(pid)
		if err != nil || p == nil {
			continue
		}
		r := running{pid: pid, rings: map[uint64]uint64{}}
		for _, line := range strings.Fields(string(told)) {
			at, _ := strconv.ParseUint(line, 16, 64)
			if w, err := p.words(at, 1); err == nil {
				r.rings[at] = w[0]
			}
		}
		n := 0
		for _, t := range targets {
			var next []byte
			switch t.kind {
			case kindRust:
				next = rustBlocks(t.old[:32], binary.LittleEndian.Uint64(t.old[32:])+4, t.rust.rounds)
			case kindGo:
				next = goThen(t.old)
			case kindGoSource:
				next = goSourceThen(t.old)
			default:
				continue
			}
			n++
			r.never = append(r.never, next[32:48], next[len(next)-64:][:16])
		}
		missing += max(0, len(r.rings)-n)
		p.mem.Close()
		all = append(all, r)
	}
	return
}

// lost is how many generators went on with what they had. Only a moment has gone by.
func (r running) lost() (n int) {
	p, err := open(r.pid)
	if err != nil {
		return
	}
	defer p.mem.Close()
	const size = 1 << 20
	time.Sleep(300 * time.Microsecond)
	for ring, next := range r.rings {
		b, _ := p.read(ring+8+next, int(min(size-next, 32<<10)))
		more, _ := p.read(ring+8, 32<<10)
		for i, never := range r.never {
			if bytes.Contains(b, never) || next > size-32<<10 && bytes.Contains(more, never) {
				n += 1 - i%2 // each has two
			}
		}
	}
	return
}
