package main

import (
	"encoding/binary"
	"math/bits"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Java's other generators are for play, but tokens are taken from them too. Their
// state is one number, and nothing follows from that. But they are objects, and each
// says of what class it is. So what proves them is where the number is: in a Random
// it is in an AtomicLong that only the Random knows of, in a SplittableRandom beside
// another that has to be odd and mixed well, and ThreadLocalRandom has it in the
// Thread itself, which also has a name.
//
// Java moves objects, and leaves what was there until it needs the room. So most that
// are found nobody uses any more, and some of what they had may be another's by now.
// Nothing leads to these. So one is taken only if something does.
const kindJavaRandom = "java-random"

const (
	randomBits = 48                 // how long the state of a Random is
	mostPlays  = 1 << 16            // more take too long to repair
	mostLeft   = 1 << 21            // a program may make a new one for each number, and leave it
	goldenStep = 0x9E3779B97F4A7C15 // what ThreadLocalRandom adds each time
)

// javaPlay is what one is, for its class.
type javaPlay int

const (
	playRandom javaPlay = iota + 1
	playSplit
	playThread
	playVirtual // of a thread that Java runs in others
)

// javaPlays is what a Java says of these.
type javaPlays struct {
	of     map[uint32]javaPlay // by class
	near   [1 << 12]bool       // whether a class may be one of them, for most are not
	atomic uint32              // the class of an AtomicLong
	text   uint32              // and of a String
	at     map[string]uint64   // how far into them their fields are
	long   int                 // how much of one has all of these
	seeds  []uint64            // the AtomicLongs that new ones are seeded from
}

// playState is where one has its number.
type playState struct {
	object uint64 // the generator, or the AtomicLong when it is one that seeds others
	class  uint32
	seed   uint64 // where the number is
	step   uint64 // what is added to it each time, if something is
	ready  uint64 // what says that a second number of nextGaussian is ready
}

func nearly(class uint32) uint32 { return class * 0x9E3779B1 >> 20 }

// javaPlaying finds the classes. Without all of their fields it knows none.
func (p *process) javaPlaying(j *hotspot, class map[string]uint64, below func(uint64) []uint64) bool {
	k := &javaPlays{of: map[uint32]javaPlay{}, at: map[string]uint64{}}
	add := func(c uint64, is javaPlay) {
		n := j.kinds.number(c)
		k.of[n], k.near[nearly(n)] = is, true
	}
	field := func(of, name string, size uint64) bool {
		at, ok := p.field(j, class[of], name)
		k.at[of+"."+name], k.long = at, max(k.long, int(at)+8)
		return ok && at >= 12 && at%size == 0 && at < 1024
	}
	const random, thread, split, long, text = "java/util/Random", "java/lang/Thread", "java/util/SplittableRandom", "AtomicLong", "java/lang/String"
	for _, c := range below(class["java/lang/Number"]) {
		if p.className(j, c) == "java/util/concurrent/atomic/AtomicLong" {
			class[long], k.atomic = c, j.kinds.number(c)
		}
	}
	if class[random] == 0 || class[thread] == 0 || class[long] == 0 || class[text] == 0 {
		return false
	}
	k.text = j.kinds.number(class[text])
	k.long = 0
	if !field(long, "value", 8) || !field(random, "seed", 4) || !field(random, "haveNextNextGaussian", 1) ||
		!field(thread, "threadLocalRandomSeed", 8) || !field(thread, "threadLocalRandomProbe", 4) || !field(thread, "name", 4) || !field(thread, "eetop", 8) {
		return false
	}
	seeds := map[uint64]string{class[random]: "seedUniquifier"}
	if class[split] != 0 {
		if !field(split, "seed", 8) || !field(split, "gamma", 8) {
			return false
		}
		add(class[split], playSplit)
		seeds[class[split]] = "defaultGen"
	}
	for all := []uint64{class[random]}; len(all) > 0; all = all[1:] {
		switch name := p.className(j, all[0]); name {
		case "java/security/SecureRandom": // neither uses what it has of a Random
			continue
		case "java/util/concurrent/ThreadLocalRandom":
			seeds[all[0]] = "seeder"
			continue
		default:
			own := strings.HasPrefix(name, "java/") || strings.HasPrefix(name, "sun/") || strings.HasPrefix(name, "jdk/")
			if !own && p.fieldsOf(j, all[0]) > 0 { // it may keep more than a Random does
				j.foreign = append(j.foreign, strings.ReplaceAll(name, "/", "."))
			}
		}
		add(all[0], playRandom)
		all = append(all, below(all[0])...)
	}
	for all := []uint64{class[thread]}; len(all) > 0; all = all[1:] {
		if strings.Contains(p.className(j, all[0]), "VirtualThread") {
			add(all[0], playVirtual)
		} else {
			add(all[0], playThread)
		}
		all = append(all, below(all[0])...)
	}
	for c, name := range seeds {
		one, ok := p.ofClass(j, c, name)
		if !ok {
			return false
		}
		if one != 0 { // or nobody asked for one yet
			k.seeds = append(k.seeds, j.objects.address(one))
		}
	}
	// Since Java 17 there are more, which a program asks for by name.
	for name, c := range class {
		if !strings.HasPrefix(name, randomSupport) && !isNewJava(name) {
			continue
		}
		for all := []uint64{c}; len(all) > 0; all = all[1:] {
			if name := p.className(j, all[0]); isNewJava(name) {
				j.foreign = append(j.foreign, strings.ReplaceAll(name, "/", "."))
			}
			all = append(all, below(all[0])...)
		}
	}
	j.plays = k
	return true
}

const randomSupport = "jdk/internal/util/random/RandomSupport$"

func isNewJava(class string) bool {
	return strings.HasPrefix(class, "jdk/random/") || strings.HasPrefix(class, "jdk/internal/random/")
}

// ofClass is what a field has that all objects of a class have in common.
func (p *process) ofClass(j *hotspot, class uint64, name string) (value uint32, ok bool) {
	at, ok := p.field(j, class, name)
	mirror := p.word(class + j.at["Klass::_java_mirror"]) // the object that has a class's own fields
	if j.at["a mirror's handle"] != 0 {
		mirror = p.word(mirror)
	}
	if !ok || mirror == 0 {
		return 0, false
	}
	return p.half(mirror + at), true
}

// atomicAt is where the number of the AtomicLong at this address is, and the number.
// Of one that nobody uses any more the end may be another object's beginning. Then the
// class of that is where after an AtomicLong a lock would be.
func (p *process) atomicAt(at uint64) (where, value uint64, ok bool) {
	j, k := p.java, p.java.plays
	from := int(k.at["AtomicLong.value"])
	b, err := p.read(at, from+12)
	if at == j.objects.base || err != nil || binary.LittleEndian.Uint32(b[8:]) != k.atomic {
		return
	}
	if next := binary.LittleEndian.Uint32(b[from+8:]); next != 0 && (j.kinds.shift > 0 || next&7 == 0) && p.className(j, j.kinds.address(next)) != "" {
		return
	}
	return at + uint64(from), binary.LittleEndian.Uint64(b[from:]), true
}

// playAt is the generator whose object is here. again is whether it was found before:
// then its lock, which may have been the end of another that is repaired by now, says
// nothing.
func (p *process) playAt(at uint64, class uint32, again bool) (t target, ok bool) {
	j, k := p.java, p.java.plays
	is := k.of[class]
	if is == 0 || at < j.objects.base || j.objects.address(j.objects.number(at)) != at {
		return
	}
	b, err := p.read(at, k.long)
	if err != nil || b[0]&3 == 3 && !again {
		return
	}
	half := func(field string) uint32 { return binary.LittleEndian.Uint32(b[k.at[field]:]) }
	long := func(field string) uint64 { return binary.LittleEndian.Uint64(b[k.at[field]:]) }
	t = target{kind: kindJavaRandom, pid: p.pid, at: at, of: at, play: playState{object: at, class: class}}
	switch is {
	case playRandom:
		long := j.objects.address(half("java/util/Random.seed"))
		where, value, is := p.atomicAt(long)
		if !is || value>>randomBits != 0 {
			return t, false
		}
		t.of, t.play.seed, t.play.ready = long, where, at+k.at["java/util/Random.haveNextNextGaussian"]
		return t, true
	case playSplit:
		step := long("java/util/SplittableRandom.gamma")
		t.play.seed, t.play.step = at+k.at["java/util/SplittableRandom.seed"], step
		return t, step&1 == 1 && bits.OnesCount64(step^step>>1) >= 24
	}
	name := j.objects.address(half("java/lang/Thread.name"))
	if is == playThread && long("java/lang/Thread.eetop") == 0 { // it has ended, or not begun
		return t, false
	}
	if half("java/lang/Thread.threadLocalRandomProbe") == 0 || name == j.objects.base || p.half(name+8) != k.text { // it has asked for none
		return t, false
	}
	t.play.seed, t.play.step = at+k.at["java/lang/Thread.threadLocalRandomSeed"], goldenStep
	return t, true
}

// sinceStart is what Java's nanoTime says now, or a little more.
func sinceStart() uint64 {
	var now syscall.Timespec
	syscall.RawSyscall(syscall.SYS_CLOCK_GETTIME, 1, uintptr(unsafe.Pointer(&now)), 0) // CLOCK_MONOTONIC
	return uint64(now.Nano()) + uint64(time.Minute)
}

// playOwners is what leads to the generators that were found.
type playOwners struct {
	p       *process
	near    []uint64 // a bit for every number that may be one of them, for most are not
	objects map[uint32]*atomic.Bool
	// Those AtomicLongs whose number is so small that they may count, or remember a
	// time: a random one hardly ever is. Then nobody but a Random may have it.
	small map[uint32]*atomic.Bool
}

func (p *process) playOwners(plays []target) *playOwners {
	o := &playOwners{p: p, near: make([]uint64, 1<<18), objects: map[uint32]*atomic.Bool{}, small: map[uint32]*atomic.Bool{}}
	add := func(to map[uint32]*atomic.Bool, at uint64) {
		n := p.java.objects.number(at)
		h := n * 0x9E3779B1 >> 8
		o.near[h>>6] |= 1 << (h & 63)
		to[n] = new(atomic.Bool)
	}
	least := max(1<<(randomBits-6), sinceStart())
	for _, t := range plays {
		add(o.objects, t.play.object)
		if t.play.ready != 0 && p.word(t.play.seed) < least {
			add(o.small, t.of)
		}
	}
	return o
}

// see looks at a word: both halves of it may lead to an object, or all of it. at is
// where it is, or 0 in a register.
func (o *playOwners) see(v, at uint64) {
	if v == 0 {
		return
	}
	one := func(n uint32, at uint64) {
		if h := n * 0x9E3779B1 >> 8; o.near[h>>6]>>(h&63)&1 == 0 {
			return
		}
		if held := o.objects[n]; held != nil {
			held.Store(true)
		}
		if other := o.small[n]; other != nil {
			k := o.p.java.plays
			if at == 0 || k.of[o.p.half(at-k.at["java/util/Random.seed"]+8)] != playRandom {
				other.Store(true)
			}
		}
	}
	one(uint32(v), at)
	if v>>32 != 0 {
		one(uint32(v>>32), at+4)
	}
	if j := o.p.java; v >= j.objects.base && (v-j.objects.base)>>j.objects.shift>>32 == 0 && j.objects.address(j.objects.number(v)) == v {
		// With little memory for objects an address is its own number, and was seen above.
		if n := j.objects.number(v); uint64(n) != v {
			one(n, 0)
		}
	}
}

// held are those that something leads to.
func (o *playOwners) held(plays []target) (held []target) {
	for _, t := range plays {
		if !o.objects[o.p.java.objects.number(t.play.object)].Load() {
			continue
		}
		if t.play.ready != 0 {
			if other := o.small[o.p.java.objects.number(t.of)]; other != nil && other.Load() {
				o.p.doubted.Store(true)
				continue
			}
		}
		held = append(held, t)
	}
	return
}

// heldPlays are those of these generators that something in the memory of the program
// leads to, or in what its threads have in hand.
func (p *process) heldPlays(plays []target) (held []target, read uint64, err error) {
	if len(plays) == 0 {
		return
	}
	o := p.playOwners(plays)
	read, err = p.each(p.writable, func(b block) {
		for i, v := range b.words[:b.fresh] {
			o.see(v, b.at+uint64(i)*8)
		}
	})
	if err != nil {
		return
	}
	threads, sure := p.threads()
	asked := false
	for _, one := range threads {
		if !one.running {
			continue
		}
		has, err := registers(one.id)
		sure, asked = sure && err == nil, true
		for _, v := range has {
			o.see(v, 0)
		}
	}
	if !sure || asked && !settled() {
		p.doubted.Store(true)
	}
	return o.held(plays), read, nil
}

// playSeeds are what new ones are seeded from.
func (p *process) playSeeds() (all []target) {
	if p.java == nil || p.java.plays == nil {
		return
	}
	for _, at := range p.java.plays.seeds {
		if where, _, ok := p.atomicAt(at); ok {
			all = append(all, target{kind: kindJavaRandom, pid: p.pid, at: at, of: at, play: playState{object: at, class: p.java.plays.atomic, seed: where}})
		}
	}
	return
}

// repairPlay gives one another number. An AtomicLong is changed only if it is as it
// was read, so a thread that has the old one in hand tries again. Those that are not
// of that kind are looked at in playsUsed.
func (p *process) repairPlay(t target, write func(uint64, []byte) error) error {
	s := t.play
	again := s.class == p.java.plays.atomic
	if !again {
		now, ok := p.playAt(s.object, s.class, true)
		again = ok && now.play == s
	}
	if !again || p.half(s.object+8) != s.class {
		return errChanged
	}
	seed := fresh(8)
	if s.ready != 0 {
		copy(seed[randomBits/8:], []byte{0, 0})
		seed[randomBits/8-1] |= 0x80 // so that it is not doubted when this copy is copied
		if ready, err := p.read(s.ready, 1); err != nil || ready[0] > 1 {
			return errChanged
		} else if ready[0] == 1 {
			if err := write(s.ready, []byte{0}); err != nil {
				return err
			}
		}
	}
	return write(s.seed, seed)
}

// playsUsed is whether a thread has the number of a ThreadLocalRandom or a
// SplittableRandom in hand. They write it back without looking, and Java may do so
// only once for many turns. So what the thread has is that number, or one that comes
// some turns later.
func (p *process) playsUsed(threads []thread, stacks [][]uint64, found []target) (used, sure bool) {
	if p.java == nil || p.java.plays == nil {
		return false, true
	}
	type state struct{ seed, back uint64 }
	var states []state
	for _, t := range found {
		if t.play.step != 0 {
			w, err := p.words(t.play.seed, 1)
			if err != nil {
				return false, false
			}
			states = append(states, state{w[0], inverse(t.play.step)})
		}
	}
	if len(states) == 0 {
		return false, true
	}
	const turns = 1 << 20
	asked := false
	for i, one := range threads {
		if !one.running {
			continue
		}
		has, err := registers(one.id)
		if err != nil {
			return false, false
		}
		asked = true
		has = append(has, stacks[i][:min(len(stacks[i]), 64)]...)
		used = used || slices.ContainsFunc(has, func(w uint64) bool {
			return w > 1<<32 && slices.ContainsFunc(states, func(s state) bool { return (w-s.seed)*s.back+turns < 2*turns })
		})
	}
	return used, !asked || settled()
}

// inverse is what undoes a multiplication by an odd number.
func inverse(n uint64) uint64 {
	x := n
	for range 5 {
		x *= 2 - n*x
	}
	return x
}
