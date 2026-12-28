package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

// A Java of the test's own, with the few parts of one that the agent looks at.
const (
	javaClass, javaPool, javaNames = 1<<20 + 4096, 1<<20 + 8192, 1<<20 + 16384
	javaArray                      = 1<<20 + 32768 // the class of arrays of bytes
	javaThread, javaTop            = 1<<20 + 40960, 3<<20 + 65536
	javaStack                      = javaTop - 32768 // up to where the thread uses it
	javaHeap                       = 2 << 20
)

func putJava(t *testing.T) (*process, func(uint64, ...uint64)) {
	p, put := memory(t)
	p.java = &hotspot{
		at: map[string]uint64{
			"JavaThread::_stack_base": 16, "JavaThread::_stack_size": 24, "Klass::_name": 24, "InstanceKlass::_constants": 32, "Symbol::_length": 4, "Symbol::_body": 6, "ObjectMonitor::_owner": 64,
			"Array<u1>::_data": 4, "Array<u2>::_data": 4,
		},
		pool: 72, objects: compressed{0, 3}, kinds: compressed{1 << 20, 0}, monitor: true, biased: true,
		sha1: 512, drbgs: []uint32{640, 768}, seeder: javaHeap + 256,
		fields: map[string]uint64{"remCount": 12, "digest": 16, "state": 20, "remainder": 24, "instantiated": 32, "reseedCounter": 12, "reseedInterval": 16},
	}
	put(javaThread+16, javaTop, 65536)
	put(javaArray+24, javaNames)
	put(javaNames, uint64(2)<<32|uint64('[')<<48|uint64('B')<<56)
	return p, put
}

// putSHA1 writes a SHA1PRNG that has given out so many of the bytes it had ready.
func putSHA1(put func(uint64, ...uint64), at uint64, mark uint64, given uint64) (state, ready uint64) {
	state, ready = at+64, at+128
	put(at, mark, 512|given<<32, javaHeap>>3|state>>3<<32, ready>>3)
	for _, array := range []uint64{state, ready} {
		put(array, append([]uint64{1, (javaArray - 1<<20) | sha1Length<<32}, words(fresh(24))...)...)
	}
	return state + 16, ready + 16
}

func TestSHA1PRNG(t *testing.T) {
	for _, c := range []struct {
		what         string
		at, mark     uint64
		stack        []uint64 // of the thread that it is left to
		found, inUse bool
	}{
		{what: "free", at: javaHeap + 1024, mark: 1, found: true},
		{what: "that seeds the others", at: javaHeap + 256, mark: 1, found: true},
		{what: "in use", at: javaHeap + 1024, mark: javaStack + 64, found: true, inUse: true},
		{what: "in use, in a new Java", at: javaHeap + 1024, mark: 8 << 3, found: true, inUse: true},
		{what: "left behind while in use", at: javaHeap + 1024, mark: javaStack + 72, found: true},
		{what: "left behind longer ago", at: javaHeap + 1024, mark: javaStack - 64, found: true},
		{what: "in use, and others wait", at: javaHeap + 1024, mark: javaNames + 1024 + 2, found: true, inUse: true},
		{what: "others waited for", at: javaHeap + 1024, mark: javaNames + 2048 + 2, found: true},
		{what: "last used by a thread", at: javaHeap + 1024, mark: javaThread + 5, stack: []uint64{1, 2, 3}, found: true},
		{what: "used by a thread that has it", at: javaHeap + 1024, mark: javaThread + 5, stack: []uint64{1, javaHeap + 1024}, found: true, inUse: true},
		{what: "used by a thread that has its number", at: javaHeap + 1024, mark: javaThread + 5, stack: []uint64{1, (javaHeap+1024)>>3<<32 | 5}, found: true, inUse: true},
		{what: "last used by a thread that ended", at: javaHeap + 1024, mark: javaThread + 1024 + 5, stack: []uint64{1, javaHeap + 1024}, found: true},
		{what: "moved from here", at: javaHeap + 1024, mark: javaHeap + 4096 + 3},
	} {
		p, put := putJava(t)
		put(javaNames+1024+64, 7) // a lock that a thread has
		put(javaStack+64, 1, 1<<40)
		put(javaStack-64, 1)
		state, ready := putSHA1(put, c.at, c.mark, 4)
		was, _ := p.read(c.at, 256)
		found := p.scanAll()
		if (len(found) == 1) != c.found {
			t.Errorf("%s: %d found", c.what, len(found))
			continue
		}
		if !c.found {
			continue
		}
		one := found[0]
		if one.live = p.javaUses(one, []thread{{sp: 4096}, {sp: javaTop + 4096}, {sp: javaStack}}, [][]uint64{{javaHeap + 1024}, nil, c.stack}); one.live != c.inUse {
			t.Errorf("%s: in use is %v", c.what, one.live)
		}
		if err := p.repair(one); err != nil {
			t.Errorf("%s: %v", c.what, err)
		}
		now, _ := p.read(c.at, 256)
		inPlace := one.live || c.at == p.java.seeder
		for i := range now {
			here := c.at + uint64(i)
			in := inPlace && (span{state, state + sha1Length}.has(here) || span{ready, ready + sha1Length}.has(here)) ||
				!inPlace && (span{c.at + 12, c.at + 16}.has(here) || span{c.at + 20, c.at + 24}.has(here))
			if !in && now[i] != was[i] {
				t.Fatalf("%s: wrote elsewhere, at %d", c.what, i)
			}
		}
		if inPlace == bytes.Equal(now[state-c.at:][:sha1Length], was[state-c.at:][:sha1Length]) || inPlace == (p.half(c.at+20) == 0) || !inPlace && p.half(c.at+12) != 0 {
			t.Errorf("%s: it has % x", c.what, now[:32])
		}
	}
	// What has another class, or a state of another length, is none.
	for what, spoil := range map[string]func(func(uint64, ...uint64), uint64){
		"another class":  func(put func(uint64, ...uint64), at uint64) { put(at+8, 513) },
		"a longer state": func(put func(uint64, ...uint64), at uint64) { put(at+72, (javaArray-1<<20)|24<<32) },
		"no state":       func(put func(uint64, ...uint64), at uint64) { put(at+16, javaHeap>>3) },
		"too many given": func(put func(uint64, ...uint64), at uint64) { put(at+8, 512|21<<32) },
	} {
		p, put := putJava(t)
		putSHA1(put, javaHeap+1024, 1, 4)
		spoil(put, javaHeap+1024)
		if found := p.scanAll(); len(found) != 0 {
			t.Error(what, "was found")
		}
	}
	p, put := putJava(t)
	putSHA1(put, javaHeap+1024, 1, 4)
	found := p.scanAll()
	if p.javaSeeds(found); len(p.doubts) != 1 {
		t.Error("nothing doubts that all was found when what seeds the others was not")
	}
	putSHA1(put, javaHeap+1024, 1, 5)
	if err := p.repair(found[0]); err != errChanged {
		t.Error("wrote over what it did not find:", err)
	}
	if put(javaHeap+1024, 0, 700); p.javaUses(found[0], nil, nil) {
		t.Error("what is there after it moved is taken for one in use")
	}
}

func TestJavaDRBG(t *testing.T) {
	p, put := putJava(t)
	put(javaHeap+512, 1, 640|9<<32, 1<<31-1, 0, 1)     // one
	put(javaHeap+1024, 1, 768|9<<32, 1<<31-1, 0, 0)    // one that has no state yet
	put(javaHeap+2048, 1, 640|9<<32, 1<<32-1, 0, 1)    // something else
	put(javaHeap+4096, 1, 641|9<<32, 1<<31-1, 0, 1, 0) // and another class
	found := p.scanAll()
	if len(found) != 1 || found[0].at != javaHeap+512+12 {
		t.Fatal(found)
	}
	if err := p.repair(found[0]); err != nil || int32(p.half(found[0].at))+1 >= 0 {
		t.Error("it would not take a new seed after another turn", err)
	}
}

// A class says where its fields are in two ways: up to Java 20 and since.
func TestJavaField(t *testing.T) {
	p, put := putJava(t)
	names := []string{"seeder", "state", "a name longer than others", "remCount"}
	put(javaClass+32, javaPool)
	for i, name := range names {
		at := uint64(javaNames + 256*(i+1))
		put(javaPool+72+uint64(i+1)*8, at)
		put(at, words(append(append([]byte{0, 0, 0, 0, byte(len(name)), 0}, name...), make([]byte, 8)...))...)
	}
	number := func(n uint32) (b []byte) { // as Java writes one
		for i := 0; ; i++ {
			if n < 191 || i == 4 {
				return append(b, byte(n+1))
			}
			n -= 191
			b = append(b, byte(192+n%64))
			n /= 64
		}
	}
	old, now := []byte{0, 0, 0, 0}, append([]byte{0, 0, 0, 0}, append(number(4), number(0)...)...)
	want := []uint32{12, 184, 70000, 20}
	for i, at := range want {
		for _, v := range []uint32{2, uint32(i + 1), 9, 0, at<<2&0xFFFF | 1, at >> 14} {
			old = binary.LittleEndian.AppendUint16(old, uint16(v))
		}
		for _, v := range [][]uint32{{uint32(i + 1), 300, at, 18, 0}, {uint32(i + 1), 300, at, 18, 1, 777}, {uint32(i + 1), 9, at, 2, 5, 7, 8}, {uint32(i + 1), 9, at, 2, 24, 1}}[i] {
			now = append(now, number(v)...)
		}
	}
	for what, b := range map[string][]byte{"InstanceKlass::_fields": old, "InstanceKlass::_fieldinfo_stream": now} {
		binary.LittleEndian.PutUint32(b, uint32(len(b)-4))
		put(javaClass+4000, words(append(b, make([]byte, 8)...))...)
		put(javaClass+48, javaClass+4000, 4)
		p.java.at[what] = 48
		p.java.at["InstanceKlass::_java_fields_count"] = 56
		for i, name := range names {
			if at, ok := p.field(p.java, javaClass, name); !ok || at != uint64(want[i]) {
				t.Errorf("%s: %s is at %d, %v", what, name, at, ok)
			}
		}
		if at, ok := p.field(p.java, javaClass, "nothing"); ok {
			t.Error("found what is not there at", at)
		}
		delete(p.java.at, what)
	}
}

// scanAll does what scan does with Java's, in memory that is a file.
func (p *process) scanAll() (found []target) {
	for at := uint64(javaHeap); at < javaHeap+8192; at += 8 {
		if t, ok := p.javaAt(at, p.half(at+8)); ok && !slices.ContainsFunc(found, func(f target) bool { return f.at == t.at }) {
			found = append(found, t)
		}
	}
	return
}

// javaRing is a program that writes all it gets from a SHA1PRNG round and round into
// a file, and what those that were found would have given next.
type javaRing struct {
	file  string
	from  int64
	never [][]byte
	about []string
}

func javaRunning(held map[int][]target) (all []javaRing) {
	for pid, targets := range held {
		r := javaRing{file: fmt.Sprintf("/proc/%d/root/tmp/ring", pid)}
		next := make([]byte, 8)
		p, err := open(pid)
		if err != nil {
			continue
		}
		if f, err := os.Open(r.file); err == nil {
			f.ReadAt(next, 0)
			f.Close()
			r.from = int64(binary.LittleEndian.Uint64(next))
			for _, t := range targets {
				if state, err := p.read(t.java.state, sha1Length); t.kind == kindSHA1PRNG && err == nil {
					gives := sha1.Sum(state)
					r.never = append(r.never, gives[:])
					lock, _ := p.read(t.java.object, 32)
					r.about = append(r.about, fmt.Sprintf("in use %v, seeds %v, at %x: % x", t.live, t.java.seeds, t.java.object, lock))
				}
			}
			all = append(all, r)
		}
		p.mem.Close()
	}
	return
}

func (r javaRing) lost() (n int) {
	f, err := os.Open(r.file)
	if err != nil {
		return
	}
	defer f.Close()
	time.Sleep(3 * time.Millisecond)
	next, size := make([]byte, 8), int64(1<<20)
	f.ReadAt(next, 0)
	to := int64(binary.LittleEndian.Uint64(next))
	part := func(from, to int64) []byte { // what is beyond it was written long before
		b := make([]byte, max(0, min(to-from, 256<<10)))
		k, _ := f.ReadAt(b, 8+from)
		return b[:k]
	}
	parts := [][]byte{part(r.from, to)}
	if to < r.from {
		parts = [][]byte{part(r.from, size), part(0, to)}
	}
	for i, never := range r.never {
		for _, b := range parts {
			if at := bytes.Index(b, never); at >= 0 {
				n++
				fmt.Printf("SOAK a SHA1PRNG went on from what it had, %d bytes later (%s)\n", at, r.about[i])
			}
		}
	}
	return
}
