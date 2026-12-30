package main

import (
	"bytes"
	"cmp"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"math"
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
		given        uint64   // of the bytes it had ready, 4 when it is not said
		found, inUse bool
	}{
		{what: "free", at: javaHeap + 1024, mark: 1, found: true},
		{what: "that seeds the others", at: javaHeap + 256, mark: 1, found: true},
		{what: "in use", at: javaHeap + 1024, mark: javaStack + 64, found: true, inUse: true},
		{what: "in the middle of many bytes", at: javaHeap + 1024, mark: javaStack + 64, given: 52, found: true, inUse: true},
		{what: "in the middle of many bytes, in a new Java", at: javaHeap + 1024, mark: 8 << 3, given: 1000, found: true, inUse: true},
		{what: "with more given than it can count", at: javaHeap + 1024, mark: 8 << 3, given: 1 << 31},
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
		state, ready := putSHA1(put, c.at, c.mark, cmp.Or(c.given, 4))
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
	// One that has no state yet matters when a thread is about to give it some.
	for _, class := range []uint64{512, 640} {
		for mark, want := range map[uint64]bool{1: false, javaStack + 64: true, javaStack + 72: false} {
			p, put := putJava(t)
			put(javaStack+64, 1, 1<<40)
			if put(javaHeap+1024, mark, 512, javaHeap>>3); class == 640 {
				put(javaHeap+1024, mark, 640, 1<<31-1, 0, 0)
			}
			if class == 512 && mark != 1 { // as the agent leaves one: what it had ready is still there
				putSHA1(put, javaHeap+1024, mark, 0)
				put(javaHeap+1024+16, javaHeap>>3)
			}
			one, ok := p.javaAt(javaHeap+1024, uint32(class))
			if ok || one.kind == "" {
				t.Errorf("one of class %d without a state is %v, %q", class, ok, one.kind)
			}
			p.stateless = []target{one}
			if got := p.javaSeeded([]thread{{sp: javaStack}}, [][]uint64{nil}); got != want {
				t.Errorf("one of class %d with the mark %x: about to get a state is %v", class, mark, got)
			}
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

// putPlays gives that Java the classes of its generators for play, by the numbers 1024
// (Random), 1032 (one of its own kinds), 1040 (SplittableRandom), 1048 (Thread), 1056
// (AtomicLong) and 1064 (String).
func putPlays(p *process) *javaPlays {
	k := &javaPlays{
		of: map[uint32]javaPlay{1024: playRandom, 1032: playRandom, 1040: playSplit, 1048: playThread}, atomic: 1056, text: 1064, long: 88,
		at: map[string]uint64{
			"AtomicLong.value": 16, "java/util/Random.seed": 24, "java/util/Random.haveNextNextGaussian": 12,
			"java/util/SplittableRandom.seed": 16, "java/util/SplittableRandom.gamma": 24,
			"java/lang/Thread.threadLocalRandomSeed": 40, "java/lang/Thread.threadLocalRandomProbe": 12, "java/lang/Thread.name": 48, "java/lang/Thread.eetop": 16,
		},
	}
	for c := range k.of {
		k.near[nearly(c)] = true
	}
	p.java.plays = k
	return k
}

func TestJavaPlays(t *testing.T) {
	const at, far, near = javaHeap + 1024, javaHeap + 4096, javaHeap + 1024 + 32
	var shift uint64 // 0 when Java has little memory for objects, as in a small machine
	random := func(put func(uint64, ...uint64), class, atomic, value uint64) {
		put(at, 1, class|1<<32, 0x3FF0000000000000, atomic>>shift)
		put(atomic, 1, 1056, value)
	}
	const step = 0x9E3779B97F4A7C15
	for _, shift = range []uint64{3, 0} {
		for _, c := range []struct {
			what    string
			make    func(put func(uint64, ...uint64))
			found   bool
			doubted bool
			seed    uint64
		}{
			{"a Random", func(put func(uint64, ...uint64)) { random(put, 1024, near, 0xDEECE66D1234) }, true, false, near + 16},
			{"one far from its number", func(put func(uint64, ...uint64)) { random(put, 1024, far, 0xDEECE66D1234) }, true, false, far + 16},
			{"one of its own kinds", func(put func(uint64, ...uint64)) { random(put, 1032, near, 0xDEECE66D1234) }, true, false, near + 16},
			{"one whose number is small", func(put func(uint64, ...uint64)) { random(put, 1024, near, 77) }, true, false, near + 16},
			{"one that may be old, for its number counts for someone else", func(put func(uint64, ...uint64)) {
				random(put, 1024, far, 77)
				put(javaHeap+7008, far>>shift<<32)
			}, false, true, 0},
			{"one that may be old, for its number is someone's time", func(put func(uint64, ...uint64)) {
				random(put, 1024, near, sinceStart()/2)
				put(javaHeap+7008, near)
			}, false, true, 0},
			{"one that nobody has", func(put func(uint64, ...uint64)) {
				random(put, 1024, near, 0xDEECE66D1234)
				put(javaHeap+7000, 0)
			}, false, false, 0},
			{"one whose number is too long", func(put func(uint64, ...uint64)) { random(put, 1024, near, 1<<48) }, false, false, 0},
			{"one whose number is something else by now", func(put func(uint64, ...uint64)) {
				random(put, 1024, near, 0xDEECE66D1234)
				put(near+8, 1064)
			}, false, false, 0},
			{"one whose number is another's lock by now", func(put func(uint64, ...uint64)) {
				random(put, 1024, near, 1)
				put(near+24, javaArray-1<<20)
			}, false, false, 0},
			{"one that has none", func(put func(uint64, ...uint64)) { put(at, 1, 1024, 0, 0) }, false, false, 0},
			{"one that moved", func(put func(uint64, ...uint64)) {
				random(put, 1024, near, 0xDEECE66D1234)
				put(at, far+3)
			}, false, false, 0},
			{"another class", func(put func(uint64, ...uint64)) { random(put, 1016, near, 0xDEECE66D1234) }, false, false, 0},
			{"a SplittableRandom", func(put func(uint64, ...uint64)) { put(at, 1, 1040, 5, step) }, true, false, at + 16},
			{"one with an even step", func(put func(uint64, ...uint64)) { put(at, 1, 1040, 5, step+1) }, false, false, 0},
			{"one with a step too plain", func(put func(uint64, ...uint64)) { put(at, 1, 1040, 5, 255) }, false, false, 0},
			{"a thread's", func(put func(uint64, ...uint64)) {
				put(at, 1, 1048|7<<32, 0x5000, 0, 0, 5, far>>shift)
				put(far, 1, 1064)
			}, true, false, at + 40},
			{"that of one that has ended", func(put func(uint64, ...uint64)) { put(at, 1, 1048|7<<32, 0, 0, 0, 5, far>>shift); put(far, 1, 1064) }, false, false, 0},
			{"that of one that asked for none", func(put func(uint64, ...uint64)) { put(at, 1, 1048, 0x5000, 0, 0, 0, far>>shift); put(far, 1, 1064) }, false, false, 0},
			{"that of one that is none any more", func(put func(uint64, ...uint64)) {
				put(at, 1, 1048|7<<32, 0x5000, 0, 0, 5, far>>shift)
				put(far, 1, 1056)
			}, false, false, 0},
		} {
			p, put := putJava(t)
			p.java.objects.shift = shift
			putPlays(p)
			put(javaHeap+7000, at>>shift) // who has it
			c.make(put)
			was, _ := p.read(javaHeap, 8192)
			found := p.scanAll()
			if (len(found) == 1) != c.found || p.doubted.Load() != c.doubted {
				t.Errorf("%s, shift %d: %d found, doubted %v", c.what, shift, len(found), p.doubted.Load())
				continue
			}
			if !c.found {
				continue
			}
			one := found[0]
			if one.play.seed != c.seed {
				t.Errorf("%s: its number is at %x, not %x", c.what, one.play.seed, c.seed)
			}
			if err := p.repair(one); err != nil {
				t.Errorf("%s: %v", c.what, err)
			}
			now, _ := p.read(javaHeap, 8192)
			for i := range now {
				here := javaHeap + uint64(i)
				if now[i] != was[i] && !(span{c.seed, c.seed + 8}).has(here) && here != one.play.ready {
					t.Errorf("%s: wrote elsewhere, at %x", c.what, here)
				}
			}
			if p.word(c.seed) == binary.LittleEndian.Uint64(was[c.seed-javaHeap:]) {
				t.Error(c.what, "has the same number")
			}
			if one.play.ready != 0 && (now[one.play.ready-javaHeap] != 0 || p.word(c.seed)>>47 != 1) {
				t.Error(c.what, "is not as a Random must be")
			}
			if again := p.scanAll(); len(again) != 1 || again[0].play != one.play {
				t.Error(c.what, "is not found again")
			}
			if put(one.play.object+8, 1016); p.repair(one) != errChanged {
				t.Error(c.what, "wrote over what it did not find")
			}
		}
	}
	// What new ones are seeded from.
	p, put := putJava(t)
	k := putPlays(p)
	put(javaHeap+512, 1, 1056, 8682522807148012)
	k.seeds = []uint64{javaHeap + 512, javaHeap + 2048}
	seeds := p.playSeeds()
	if len(seeds) != 1 || seeds[0].play.seed != javaHeap+528 {
		t.Fatal(seeds)
	}
	if err := p.repair(seeds[0]); err != nil || p.word(javaHeap+528) == 8682522807148012 {
		t.Error("what seeds new ones was not repaired:", err)
	}
	if put(javaHeap+520, 1024); p.repair(seeds[0]) != errChanged {
		t.Error("wrote over what is no AtomicLong")
	}
}

func TestInverse(t *testing.T) {
	for _, n := range []uint64{1, 3, goldenStep, math.MaxUint64} {
		if n*inverse(n) != 1 {
			t.Error(n, inverse(n))
		}
	}
}

// playing is what one of Java's generators for play had.
type playing struct {
	target
	was   uint64
	about []byte
}

func playsWere(held map[int][]target) (all []playing) {
	for pid, targets := range held {
		p, err := open(pid)
		if err != nil {
			continue
		}
		for _, t := range targets {
			if t.kind == kindJavaRandom {
				about, _ := p.read(t.play.seed-16, 48)
				all = append(all, playing{t, p.word(t.play.seed), about})
			}
		}
		p.mem.Close()
	}
	return
}

// playsLost is how many go on from what they had: a few turns further.
func playsLost(plays []playing) (n int) {
	if len(plays) == 0 {
		return
	}
	p, err := open(plays[0].pid)
	if err != nil {
		return
	}
	defer p.mem.Close()
	for _, t := range plays {
		now, then := p.word(t.play.seed), t.was
		if t.play.ready != 0 && then < 1<<20 { // it was only being made, or is none
			continue
		}
		for turn := 0; turn < 4096; turn++ {
			if now == then {
				n++
				about, _ := p.read(t.play.seed-16, 48)
				fmt.Printf("SOAK a generator of Java's went on from what it had, %d turns later: %x, %+v, % x, now % x\n", turn, t.of, t.play, t.about, about)
				break
			}
			switch {
			case t.play.step != 0:
				then += t.play.step
			case t.play.ready != 0:
				then = (then*0x5DEECE66D + 0xB) & (1<<randomBits - 1)
			default:
				turn = 4096
			}
		}
	}
	return
}

// scanAll does what scan does with Java's, in memory that is a file.
func (p *process) scanAll() (found []target) {
	var plays []target
	for at := uint64(javaHeap); at < javaHeap+8192; at += 8 {
		if t, ok := p.javaAt(at, p.half(at+8)); ok && t.kind == kindJavaRandom {
			plays = append(plays, t)
		} else if ok && !slices.ContainsFunc(found, func(f target) bool { return f.at == t.at }) {
			found = append(found, t)
		}
	}
	if len(plays) == 0 {
		return
	}
	owners := p.playOwners(plays)
	for at := uint64(javaHeap); at < javaHeap+8192; at += 8 {
		owners.see(p.word(at), at)
	}
	return append(found, owners.held(plays)...)
}

// javaRing is a program that writes all it gets from a SHA1PRNG round and round into
// a file, and the SHA1PRNGs that it has.
type javaRing struct {
	file  string
	from  int64
	last  []byte // what was written before that
	all   []sha1Seen
	again string // what else a second look found, when the first may have missed it
	live  bool   // a thread was in one
}

// sha1Seen is one, as it was.
type sha1Seen struct {
	state []byte
	found bool
	about string
}

const (
	ringSize = 1 << 20
	ringDraw = 100 // bytes at a time
)

// sha1Before is the state of a SHA1PRNG before it gave this, as Java adds them: byte by
// byte, each with its sign.
func sha1Before(state, gave []byte) []byte {
	was, carry := make([]byte, sha1Length), 1
	for i := range was {
		was[i] = byte(int(state[i]) - int(gave[i]) - carry)
		carry = (int(int8(was[i])) + int(int8(gave[i])) + carry) >> 8
	}
	return was
}

// gave is whether one with this state has given that.
func (s sha1Seen) gave(that []byte) bool {
	one := sha1.Sum(sha1Before(s.state, that))
	return bytes.Equal(one[:], that)
}

// part is what the ring has from there on.
func (r javaRing) part(from int64) []byte {
	b := make([]byte, sha1Length)
	if f, err := os.Open(r.file); err == nil {
		f.ReadAt(b, 8+from)
		f.Close()
	}
	return b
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
			sure := false
			r.last = r.part(max(0, r.from-sha1Length))
			for _, t := range targets {
				if state, err := p.read(t.java.state, sha1Length); t.kind == kindSHA1PRNG && err == nil {
					lock, _ := p.read(t.java.object, 32)
					one := sha1Seen{state, true, fmt.Sprintf("in use %v, seeds %v, at %x: % x", t.live, t.java.seeds, t.java.object, lock)}
					sure, r.live = sure || one.gave(r.last), r.live || t.live
					r.all = append(r.all, one)
				}
			}
			if !sure {
				r.lookAgain(p, targets)
			}
			all = append(all, r)
		}
		p.mem.Close()
	}
	return
}

// lookAgain collects what the agent does not take for a SHA1PRNG though it is of that
// class, without what usually says which pages are there.
func (r *javaRing) lookAgain(p *process, targets []target) {
	g := &guard{libraries: map[string]library{}}
	g.learnMakers()
	if g.judge(p); p.java == nil {
		return
	}
	again, read, err := p.scan()
	r.again = fmt.Sprintf("found %v, and then %v in %d MB, %v", count(targets), count(again), read>>20, err)
	for _, s := range p.writable {
		for at := s.from; at < s.to; at += page {
			w, err := p.words(at, page/8)
			for i, v := range w {
				o := at + uint64(i)*8 - 8
				if err != nil || uint32(v) != p.java.sha1 || slices.ContainsFunc(targets, func(t target) bool { return t.java.object == o }) {
					continue
				}
				b, wrong := p.read(o, 40)
				array := p.java.objects.address(binary.LittleEndian.Uint32(b[p.java.fields["state"]:]))
				state, _ := p.read(array+16, sha1Length)
				head, _ := p.read(array, 16)
				_, whole := p.read(o, 256)
				_, now := p.javaAt(o, uint32(v))
				r.all = append(r.all, sha1Seen{state, false, fmt.Sprintf("at %x of %x-%x, taken now %v, %v, %v: % x, its state % x", o, s.from, s.to, now, wrong, whole, b, head)})
			}
		}
	}
}

func (r javaRing) lost() (n int) {
	f, err := os.Open(r.file)
	if err != nil {
		return
	}
	defer f.Close()
	time.Sleep(3 * time.Millisecond)
	next, size := make([]byte, 8), int64(ringSize)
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
	for _, one := range r.all {
		if !one.found {
			continue
		}
		never := sha1.Sum(one.state)
		for _, b := range parts {
			if at := bytes.Index(b, never[:]); at >= 0 {
				n++
				fmt.Printf("SOAK a SHA1PRNG went on from what it had, %d bytes later (%s)\n", at, one.about)
			}
		}
	}
	// The busiest must be among them. What it gave last is at the end of the ring, or
	// is one of the parts of what was on its way there.
	if r.again == "" || r.live || to == r.from || r.from < sha1Length || r.from+2*ringDraw > size {
		return
	}
	gave := [][]byte{r.last}
	for at := int64(0); at < ringDraw; at += sha1Length {
		gave = append(gave, r.part(r.from+at))
	}
	if !bytes.Equal(r.part(r.from-sha1Length), r.last) { // it went all the way round since
		return
	}
	is := func(s sha1Seen) bool { return slices.ContainsFunc(gave, s.gave) }
	if slices.ContainsFunc(r.all, func(s sha1Seen) bool { return s.found && is(s) }) {
		return
	}
	n++
	fmt.Printf("SOAK MISSED: the busiest SHA1PRNG was not among those that were %s\n", r.again)
	for _, s := range r.all {
		if is(s) {
			fmt.Printf("SOAK MISSED it was %s\n", s.about)
		}
	}
	return
}
