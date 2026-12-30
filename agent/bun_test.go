package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math/rand/v2"
	"os"
	"slices"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// bunLost is how many of Bun's went on with what they had. Only a moment has gone by.
func bunLost(targets []target) (n int) {
	time.Sleep(300 * time.Microsecond)
	for _, t := range targets {
		p, err := open(t.pid)
		if err != nil {
			continue
		}
		same := func(at uint64, old []byte) bool {
			now, err := p.read(at, len(old))
			return err == nil && bytes.Equal(now, old)
		}
		switch t.kind {
		case kindBoring:
			if same(t.at, t.old[:aesWords*4]) {
				n++
			}
		case kindStore:
			if len(t.old) >= 24 && same(t.at+uint64(len(t.old))-24, t.old[len(t.old)-16:]) {
				n++
			}
		case kindRC4:
			if binary.LittleEndian.Uint32(t.old[260:]) > 0 && same(t.of, t.old) {
				n++
			}
		}
		p.mem.Close()
	}
	return
}

// What FIPS 197 says that must follow from its key.
func TestAES(t *testing.T) {
	key, _ := hex.DecodeString("603deb1015ca71be2b73aef0857d77811f352c073b6108d72d9810a30914dff4")
	all := aesKeys(key)
	if len(all) != 240 || hex.EncodeToString(all[224:]) != "fe4890d1e6188d0b046df344706c631e" {
		t.Errorf("%x", all)
	}
}

func TestBun(t *testing.T) {
	const size, code = 3 * chunk, 0x7f0000001000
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
	boring := func(change func(b []byte)) []byte {
		b := append(aesKeys(fresh(32)), number(14, code+16, code+64, rand.Uint64()|1<<62, rand.Uint64()|1<<62, 77, 1, 1, 76)...)
		if change != nil {
			change(b)
		}
		return b
	}
	store := func(used int) []byte {
		b := fresh(storeSize)
		clear(b[:used])
		if used < storeSize {
			b[used] |= 1
		}
		return append(b, number(uint64(used))...)
	}
	order := func(left uint32) []byte {
		b := []byte{0, 5, 9}
		for _, v := range rand.Perm(256) {
			b = append(b, byte(v))
		}
		return binary.LittleEndian.AppendUint32(append(b, 0), left)
	}
	for _, c := range []struct {
		what    string
		lie     []byte
		pointed bool   // whether something says where it begins
		kind    string // or none
		from    int    // what the repair changes
		to      int
		making  bool
	}{
		{"BoringSSL's", boring(nil), false, kindBoring, 0, 280, false},
		{"an older one", boring(func(b []byte) { copy(b[288:], number(1, 76, 0)) }), false, kindBoring, 0, 280, false},
		{"one that just gave some", boring(func(b []byte) { b[304]-- }), false, "", 0, 0, true},
		{"what encrypts a program's data", boring(func(b []byte) { copy(b[264:], number(rand.Uint64()|1<<62, 0, 33, 0, 0, 0)) }), false, "", 0, 0, false},
		{"what does so before something else", boring(func(b []byte) { copy(b[264:], number(region+64, region+128, 77, 1, 1, 76)) }), false, "", 0, 0, false},
		{"one that takes a new key", boring(func(b []byte) { b[100]++ }), false, "", 0, 0, true},
		{"one with functions elsewhere", boring(func(b []byte) { b[255] = 1 }), false, "", 0, 0, false},
		{"one that gave more than it may", boring(func(b []byte) { b[305] = 0xFF; b[283] = 0xFF }), false, "", 0, 0, false},
		{"a store", store(160), true, kindStore, 160, 2048, false},
		{"one that counts first, as other things in Bun do", append(number(1), append([]byte{0}, bytes.Repeat([]byte{0x9D, 0x3C, 0x71}, 683)[:2047]...)...), true, "", 0, 0, false},
		{"a store used up to within a word", store(1003), true, kindStore, 1003, 2048, false},
		{"a store with just enough left", store(1984), true, kindStore, 1984, 2048, false},
		{"a store with hardly anything left", store(2038), true, "", 0, 0, true},
		{"zeros, an address and their length", append(make([]byte, 2040), number(region+64, 2040)...), true, "", 0, 0, false},
		{"zeros, a text and their length", append(append(make([]byte, 1024), bytes.Repeat([]byte("a text, "), 128)...), number(1024)...), true, "", 0, 0, false},
		{"a store that nobody has", store(160), false, "", 0, 0, false},
		{"a store with nothing left", store(2048), true, "", 0, 0, false},
		{"one that counts wrong", func() []byte { b := store(160); b[2048] = 168; return b }(), true, "", 0, 0, false},
		{"one with something left behind", func() []byte { b := store(160); b[40] = 1; return b }(), true, "", 0, 0, false},
		{"WebKit's RC4", order(1234), false, kindRC4, 260, 264, false},
		{"one that may give too much", order(rc4Most + 1), false, "", 0, 0, false},
		{"one with a byte twice", func() []byte { b := order(1234); b[30] = b[200]; return b }(), false, "", 0, 0, false},
	} {
		for _, shift := range []int{0, 8, 240, 256, 312, 1024, 2048, 2056, page} {
			clear(mapped)
			start := chunk - shift
			copy(mapped[start:], c.lie)
			if c.pointed {
				binary.LittleEndian.PutUint64(mapped[2*chunk:], region+uint64(start))
			}
			before := slices.Clone(mapped)
			p := &process{pid: os.Getpid(), mem: mem, writable: spans{{region, region + size}}, statics: spans{{region, region + size}},
				code: spans{{code, code + page}}, nature: nature{bun: true, boring: true}}
			found, _, err := p.scan()
			if err != nil || len(found) > 1 || len(found) == 1 != (c.kind != "") || len(found) == 1 && found[0].kind != c.kind || (p.making != "" || p.encrypts) != c.making {
				t.Fatalf("%s, %d before a block's end: %v, %q, %v", c.what, shift, found, p.making, err)
			}
			if c.kind == "" {
				continue
			}
			if err := p.repair(found[0]); err != nil {
				t.Fatal(c.what, err)
			}
			if bytes.Equal(mapped[start+c.from:start+c.to], before[start+c.from:start+c.to]) {
				t.Error(c.what, "has what it had")
			}
			if c.kind == kindBoring { // a copy of the copy, in which nobody took any
				again, _, err := p.scan()
				if err != nil || len(again) != 1 || p.repair(again[0]) != nil || bytes.Equal(mapped[start+c.from:start+c.to], before[start+c.from:start+c.to]) {
					t.Error(c.what, "has after two copies what it had")
				}
			}
			if c.kind == kindBoring && !bytes.Equal(mapped[start+240:start+264], before[start+240:start+264]) {
				t.Error(c.what, "has lost its functions")
			}
			copy(mapped[start+c.from:start+c.to], before[start+c.from:start+c.to])
			if !bytes.Equal(mapped, before) {
				t.Error(c.what, "wrote elsewhere")
			}
			mapped[start+c.from] ^= 1
			if err := p.repair(found[0]); err != errChanged {
				t.Error(c.what, "wrote what it did not find: ", err)
			}
		}
	}
}
