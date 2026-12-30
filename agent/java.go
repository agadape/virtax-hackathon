package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Java's SecureRandom takes new bytes from the kernel all the time. But two that a
// program can choose instead make all they give out of what they keep: SHA1PRNG, from
// which Tomcat takes the ids of its sessions, and DRBG. Both are objects in Java's
// memory. It moves them as it likes, but its library has tables that tell a debugger
// where its classes and their fields are. With those the agent asks it.
const (
	kindSHA1PRNG = "java-sha1prng"
	kindDRBG     = "java-drbg"
)

var (
	java     = regexp.MustCompile(`/libjvm\.so`)
	javaOne8 = regexp.MustCompile(`^25\.\d+-b`) // the one release of HotSpot whose number is not Java's

	// ownJava are the classes that others see a SecureRandom's work in, of which the
	// agent knows what they keep.
	ownJava = []string{sha1PRNG, "sun/security/provider/DRBG", "sun/security/provider/NativePRNG", "sun/security/provider/NativePRNG$Blocking", "sun/security/provider/NativePRNG$NonBlocking"}
)

const (
	sha1PRNG     = "sun/security/provider/SecureRandom"
	sha1Length   = 20
	mostSiblings = 1 << 18 // more classes than any program has
)

// compressed is how Java writes an address as a number of 32 bits.
type compressed struct{ base, shift uint64 }

func (c compressed) address(n uint32) uint64 { return c.base + uint64(n)<<c.shift }
func (c compressed) number(a uint64) uint32  { return uint32((a - c.base) >> c.shift) }

// hotspot is what a Java tells of itself.
type hotspot struct {
	version         string
	at              map[string]uint64 // by "Type::field", how far into one a field is, or where it is when all have the same
	pool            uint64            // how long a ConstantPool is before what is in it
	objects, kinds  compressed
	biased, monitor bool // whether an object's lock may keep its last owner, and whether it says where the rest of it is

	sha1    uint32            // the class of SHA1PRNG
	drbgs   []uint32          // those of DRBG
	fields  map[string]uint64 // how far into those theirs are
	seeder  uint64            // the SHA1PRNG that seeds all that have no state
	foreign []string          // classes that make random numbers, of which the agent knows nothing
	plays   *javaPlays        // and those that are not for secrets, when all was found
}

// javaState is what more there is to know of one.
type javaState struct {
	object    uint64
	state     uint64 // the bytes that a SHA1PRNG makes all others of
	remainder uint64 // and those it has ready
	seeds     bool   // it is the one that seeds others
}

// text0 reads a text that ends with a 0.
func (p *process) text0(at uint64) string {
	b := make([]byte, 128)
	n, _ := p.mem.ReadAt(b, int64(at))
	s, _, _ := strings.Cut(string(b[:n]), "\x00")
	return s
}

func (p *process) word(at uint64) uint64 {
	w, err := p.words(at, 1)
	if err != nil {
		return 0
	}
	return w[0]
}

func (p *process) half(at uint64) uint32 {
	b, err := p.read(at, 4)
	if err != nil {
		return 0
	}
	return binary.LittleEndian.Uint32(b)
}

// javaTold reads the tables, and finds the classes that keep random state. It fails
// when something there is not as the agent knows it.
func (p *process) javaTold(structs, types uint64) (j *hotspot, err error) {
	j = &hotspot{at: map[string]uint64{}, fields: map[string]uint64{}, monitor: true}
	names := map[uint64]string{0: ""}
	name := func(at uint64) string {
		if _, known := names[at]; !known {
			names[at] = p.text0(at)
		}
		return names[at]
	}
	object := ""
	for e, last := p.word(structs), false; !last; e += 256 * 48 { // a type, a field, the field's type, whether all have the same, how far, where
		w, _ := p.words(e, 256*6)
		for ; len(w) > 0 && !last; w = w[6:] {
			if last = w[0] == 0 || w[1] == 0; last {
				break
			}
			field, where := name(w[0])+"::"+name(w[1]), w[4]
			if uint32(w[3]) != 0 {
				where = w[5]
			}
			j.at[field] = where
			if strings.Contains(field, "Object_klass") {
				object = field
			}
			if field == "Klass::_java_mirror" && name(w[2]) == "OopHandle" {
				j.at["a mirror's handle"] = 1
			}
		}
		if len(j.at) > 1<<16 {
			return nil, fmt.Errorf("its table has no end")
		}
	}
	sizes := map[string]uint64{}
	for e, last := p.word(types), false; !last && len(sizes) < 1<<16; e += 256 * 40 { // a type, what it is a kind of, three numbers, how long
		w, _ := p.words(e, 256*5)
		for ; len(w) > 0 && !last; w = w[5:] {
			if last = w[0] == 0; !last {
				sizes[name(w[0])] = w[4]
			}
		}
	}
	j.pool = sizes["ConstantPool"]
	// Before Java 17 the numbers of an address were somewhere else, and since 24 they have other names.
	first := func(names ...string) (uint64, bool) {
		for _, name := range names {
			if at, known := j.at[name]; known {
				return at, true
			}
		}
		return 0, false
	}
	var where [4]uint64
	for i, names := range [][]string{
		{"CompressedOops::_base", "CompressedOops::_narrow_oop._base", "Universe::_narrow_oop._base"},
		{"CompressedOops::_shift", "CompressedOops::_narrow_oop._shift", "Universe::_narrow_oop._shift"},
		{"CompressedKlassPointers::_base", "CompressedKlassPointers::_narrow_klass._base", "Universe::_narrow_klass._base"},
		{"CompressedKlassPointers::_shift", "CompressedKlassPointers::_narrow_klass._shift", "Universe::_narrow_klass._shift"},
	} {
		at, known := first(names...)
		if !known {
			return nil, fmt.Errorf("it does not say %s", names[0])
		}
		where[i] = at
	}
	j.objects = compressed{p.word(where[0]), uint64(p.half(where[1]))}
	j.kinds = compressed{p.word(where[2]), uint64(p.half(where[3]))}
	for _, needed := range []string{"Klass::_name", "Klass::_subklass", "Klass::_next_sibling", "Klass::_java_mirror", "InstanceKlass::_constants", "Symbol::_length", "Symbol::_body", "ObjectMonitor::_owner", "JavaThread::_stack_base", "JavaThread::_stack_size", "Array<u2>::_data", "Array<u1>::_data", object} {
		if _, known := j.at[needed]; !known {
			return nil, fmt.Errorf("it does not say %s", needed)
		}
	}
	if j.pool == 0 || j.objects.shift > 8 || j.kinds.shift > 16 {
		return nil, fmt.Errorf("its numbers make no sense")
	}

	flags := p.flags(j, sizes, first)
	for flag, want := range map[string]bool{"UseCompressedOops": true, "UseCompressedClassPointers": true, "UseCompactObjectHeaders": false, "UseZGC": false, "UseShenandoahGC": false} {
		if is, known := flags[flag]; known && is != want || !known && want {
			return nil, fmt.Errorf("its %s is %v", flag, is)
		}
	}
	j.biased, j.monitor = flags["UseBiasedLocking"], !flags["UseObjectMonitorTable"]
	j.version = p.text0(p.word(j.at["Abstract_VM_Version::_s_vm_release"]))
	if javaOne8.MatchString(j.version) {
		j.version = "8"
	}
	j.version, _, _ = strings.Cut(j.version, ".")
	j.version, _, _ = strings.Cut(j.version, "+")

	return j, p.javaClasses(j, p.word(j.at[object]))
}

// flags are how this Java was told to work.
func (p *process) flags(j *hotspot, sizes map[string]uint64, first func(...string) (uint64, bool)) map[string]bool {
	flags := map[string]bool{}
	kind := "JVMFlag"
	if sizes[kind] == 0 {
		kind = "Flag" // in Java 8
	}
	all, _ := first(kind + "::flags")
	many, _ := first(kind + "::numFlags")
	b, err := p.read(p.word(all), int(min(p.word(many), 1<<14)*sizes[kind]))
	if err != nil {
		return flags
	}
	for size := int(sizes[kind]); size >= 16 && len(b) >= size; b = b[size:] {
		name, value := binary.LittleEndian.Uint64(b[j.at[kind+"::_name"]:]), binary.LittleEndian.Uint64(b[j.at[kind+"::_addr"]:])
		if name == 0 || value == 0 {
			continue
		}
		if is, err := p.read(value, 1); err == nil && is[0] <= 1 {
			flags[p.text0(name)] = is[0] == 1
		}
	}
	return flags
}

// javaClasses finds the classes, from the one that all others are kinds of.
func (p *process) javaClasses(j *hotspot, object uint64) error {
	below := func(class uint64) (all []uint64) {
		for c := p.word(class + j.at["Klass::_subklass"]); c != 0 && len(all) < mostSiblings; c = p.word(c + j.at["Klass::_next_sibling"]) {
			all = append(all, c)
		}
		return
	}
	class, of := map[string]uint64{}, map[string][]uint64{}
	for _, c := range below(object) {
		switch name := p.className(j, c); name {
		case "java/util/Random", "java/security/SecureRandomSpi", "sun/security/provider/AbstractDrbg", sha1PRNG + "$SeederHolder", "java/lang/Thread", "java/lang/Number", "java/lang/String", "java/util/SplittableRandom",
			randomSupport + "AbstractSpliteratorGenerator":
			class[name] = c
			if name != "java/lang/Thread" {
				of[name] = below(c)
			}
		default:
			if isNewJava(name) {
				class[name] = c
			}
		}
	}
	if class["java/util/Random"] == 0 && len(of) > 0 {
		return fmt.Errorf("its classes were not found")
	}
	for _, c := range of["java/util/Random"] {
		if p.className(j, c) == "java/security/SecureRandom" {
			of["java/security/SecureRandomSpi"] = append(of["java/security/SecureRandomSpi"], below(c)...)
		}
	}
	for _, c := range of["java/security/SecureRandomSpi"] {
		name := p.className(j, c)
		if name == sha1PRNG {
			j.sha1 = j.kinds.number(c)
			for _, field := range []string{"digest", "state", "remainder", "remCount"} {
				at, ok := p.field(j, c, field)
				if !ok || at < 12 || at >= 64 || at%4 != 0 {
					return fmt.Errorf("its SHA1PRNG has no %s", field)
				}
				j.fields[field] = at
			}
		} else if !slices.Contains(ownJava, name) {
			j.foreign = append(j.foreign, strings.ReplaceAll(name, "/", "."))
		}
	}
	if c := class["sun/security/provider/AbstractDrbg"]; c != 0 {
		for _, field := range []string{"instantiated", "reseedCounter", "reseedInterval"} {
			at, ok := p.field(j, c, field)
			if !ok || at < 12 || at >= 256 {
				return fmt.Errorf("its DRBG has no %s", field)
			}
			j.fields[field] = at
		}
		for all := of["sun/security/provider/AbstractDrbg"]; len(all) > 0; all = all[1:] {
			j.drbgs = append(j.drbgs, j.kinds.number(all[0]))
			all = append(all, below(all[0])...)
		}
	}
	if c := class[sha1PRNG+"$SeederHolder"]; c != 0 {
		seeder, ok := p.ofClass(j, c, "seeder")
		if !ok {
			return fmt.Errorf("what seeds its SHA1PRNG was not found")
		}
		if seeder != 0 { // or it is about to make one
			j.seeder = j.objects.address(seeder)
		}
	}
	p.javaPlaying(j, class, below)
	return nil
}

func (p *process) symbol(j *hotspot, at uint64) string {
	n, err := p.read(at+j.at["Symbol::_length"], 2)
	if err != nil {
		return ""
	}
	b, _ := p.read(at+j.at["Symbol::_body"], int(binary.LittleEndian.Uint16(n)))
	return string(b)
}

func (p *process) className(j *hotspot, class uint64) string {
	return p.symbol(j, p.word(class+j.at["Klass::_name"]))
}

// field is how far into an object one of its class's fields is. Up to Java 20 a
// class has a table of them, with six numbers for each, and then a list of numbers
// of which the small ones are one byte long.
func (p *process) field(j *hotspot, class uint64, name string) (offset uint64, ok bool) {
	pool := p.word(class+j.at["InstanceKlass::_constants"]) + j.pool
	named := func(i uint32) bool { return p.symbol(j, p.word(pool+uint64(i)*8)) == name }
	if fields, known := j.at["InstanceKlass::_fields"]; known {
		all := p.word(class + fields)
		b, err := p.read(all+j.at["Array<u2>::_data"], int(min(p.half(all), 1<<16))*2)
		many, _ := p.read(class+j.at["InstanceKlass::_java_fields_count"], 2)
		for n := binary.LittleEndian.Uint16(many); err == nil && n > 0 && len(b) >= 12; n, b = n-1, b[12:] {
			if named(uint32(binary.LittleEndian.Uint16(b[2:]))) {
				return uint64(binary.LittleEndian.Uint32(b[8:]) >> 2), true
			}
		}
		return
	}
	fields, known := j.at["InstanceKlass::_fieldinfo_stream"]
	if !known {
		return
	}
	all := p.word(class + fields)
	b, _ := p.read(all+j.at["Array<u1>::_data"], int(min(p.half(all), 1<<16)))
	next := func() (n uint32) {
		for i := range 5 {
			if len(b) == 0 {
				return
			}
			v := uint32(b[0]) - 1
			b = b[1:]
			if n += v << (6 * i); v < 191 {
				return
			}
		}
		return
	}
	many := next()
	next() // those that Java added itself come after
	for ; many > 0 && len(b) > 0; many-- {
		names, _, at, _, more := next(), next(), next(), next(), next()
		for _, bit := range []uint32{1, 4, 16} { // it has a value from the start, a type with others in it, a place of its own
			if more&bit != 0 {
				next()
			}
		}
		if named(names) {
			return uint64(at), true
		}
	}
	return
}

// fieldsOf is how many fields a class has of its own.
func (p *process) fieldsOf(j *hotspot, class uint64) int {
	if _, known := j.at["InstanceKlass::_fields"]; known {
		b, _ := p.read(class+j.at["InstanceKlass::_java_fields_count"], 2)
		return int(binary.LittleEndian.Uint16(b))
	}
	all := p.word(class + j.at["InstanceKlass::_fieldinfo_stream"])
	b, _ := p.read(all+j.at["Array<u1>::_data"], 1)
	return int(b[0]) - 1 // of that many or more, when it is large
}

// sha1Array is where the bytes of such an array are, when this is one.
func (p *process) sha1Array(n uint32) (uint64, bool) {
	at := p.java.objects.address(n)
	w, err := p.words(at, 2)
	if n == 0 || err != nil || w[1]>>32 != sha1Length || p.className(p.java, p.java.kinds.address(uint32(w[1]))) != "[B" {
		return 0, false
	}
	return at + 16, true
}

// javaAt is the generator whose object is here, when its class is one of those. What
// was moved from here is still found, and is not one any more. One that has no state
// yet is none either, but it comes with its kind: a thread may be about to give it some.
func (p *process) javaAt(at uint64, class uint32) (t target, ok bool) {
	j := p.java
	if j.plays != nil && j.plays.near[nearly(class)] {
		if t, ok := p.playAt(at, class, false); ok || j.plays.of[class] != 0 {
			return t, ok
		}
	}
	if at < j.objects.base || class != j.sha1 && !slices.Contains(j.drbgs, class) {
		return
	}
	b, err := p.read(at, 256)
	if err != nil || b[0]&3 == 3 || j.objects.address(j.objects.number(at)) != at {
		return
	}
	half := func(field string) uint32 { return binary.LittleEndian.Uint32(b[j.fields[field]:]) }
	if class != j.sha1 {
		if b[j.fields["instantiated"]] > 1 || int32(half("reseedInterval")) <= 0 {
			return
		}
		where := at + j.fields["reseedCounter"]
		return target{kind: kindDRBG, pid: p.pid, at: where, of: at, old: b[8:12], java: javaState{object: at}}, b[j.fields["instantiated"]] == 1
	}
	state, has := p.sha1Array(half("state"))
	remainder, ready := p.sha1Array(half("remainder"))
	if half("state") == 0 && (ready || half("remainder") == 0) && half("remCount") == 0 && half("digest") != 0 {
		return target{kind: kindSHA1PRNG, pid: p.pid, at: at, of: at, old: b[8:32], java: javaState{object: at}}, false
	}
	// While it gives out bytes it counts all of them, and only then takes away whole states.
	given := half("remCount")
	if !has || !ready && half("remainder") != 0 || half("digest") == 0 || given > sha1Length && b[0]&7 == 1 || given > math.MaxInt32 {
		return
	}
	return target{kind: kindSHA1PRNG, pid: p.pid, at: at, of: at, old: b[8:32], java: javaState{at, state, remainder, at == j.seeder}, bytes: []span{{state, state + sha1Length}}}, true
}

// javaSeeds doubts whether all was found when what seeds the others was not.
func (p *process) javaSeeds(found []target) {
	if p.java != nil && p.java.seeder != 0 && !slices.ContainsFunc(found, func(t target) bool { return t.java.seeds }) {
		p.doubts = append(p.doubts, fmt.Errorf("what seeds Java's SHA1PRNG was not found"))
	}
}

// repairJava gives one of Java's fresh state. A DRBG takes a new seed when it has
// counted too far. A SHA1PRNG that has no state is given some by the one that seeds
// them all. That is better than to write into its state: when nothing uses it any
// more the object may still lie there, but its state be something else by now. The one
// that seeds the others is always in use, and so is one that a thread is in.
func (p *process) repairJava(t target, write func(uint64, []byte) error) error {
	j := t.java
	if b, err := p.read(j.object+8, len(t.old)); err != nil || !bytes.Equal(b, t.old) {
		return errChanged
	}
	if t.kind == kindDRBG {
		return write(t.at, []byte{0, 0, 0, 0x80})
	}
	if j.seeds || t.live {
		if j.remainder != 0 {
			if err := write(j.remainder, fresh(sha1Length)); err != nil {
				return err
			}
		}
		return write(j.state, fresh(sha1Length))
	}
	if err := write(j.object+p.java.fields["remCount"], make([]byte, 4)); err != nil {
		return err
	}
	return write(j.object+p.java.fields["state"], make([]byte, 4))
}

// javaHolds adds what the threads that compute have in their registers to what is on
// their stacks. Where a lock keeps its last owner that is needed: what Java made of
// a generator's code may have the generator nowhere else.
func (p *process) javaHolds(threads []thread, stacks [][]uint64, found []target) (sure bool) {
	if p.java == nil || !p.java.biased || !slices.ContainsFunc(found, func(t target) bool { return t.java.object != 0 }) {
		return true
	}
	asked := false
	sure = true
	for i, one := range threads {
		if one.running {
			has, err := registers(one.id)
			stacks[i], sure, asked = append(stacks[i], has...), sure && err == nil, true
		}
	}
	return sure && (!asked || settled())
}

// javaUses is whether a thread is in one of Java's generators: they lock themselves
// meanwhile. What the lock's word means differs with how Java locks. It may be left
// from before in what Java moved away from, and an older Java leaves a lock to the
// last thread that had it. So what the thread has in hand has to agree.
func (p *process) javaUses(t target, threads []thread, stacks [][]uint64) bool {
	b, err := p.read(t.java.object, 12)
	if err != nil || !bytes.Equal(b[8:], t.old[:4]) { // it was let go on, and something else is here by now
		return false
	}
	switch mark := binary.LittleEndian.Uint64(b); {
	case mark&3 == 3:
		return false
	case mark&3 == 2:
		return !p.java.monitor || p.word(mark&^3+p.java.at["ObjectMonitor::_owner"]) != 0
	case mark&3 == 0: // up to Java 22 that is where on the thread's stack the word is meanwhile
		ended := false
		for _, one := range threads {
			if in, ok := p.writable.of(one.sp); ok && in.has(mark) { // the next thread's stack may lie in it too
				if mark >= one.sp {
					return p.word(mark)&7 == 1
				}
				ended = true
			}
		}
		return !ended
	case mark&7 == 5 && p.java.biased:
		last := mark &^ 1023
		top, n := p.word(last+p.java.at["JavaThread::_stack_base"]), p.java.objects.number(t.java.object)
		low := top - p.word(last+p.java.at["JavaThread::_stack_size"])
		for i, one := range threads {
			if last != 0 && one.sp >= low && one.sp < top {
				return slices.ContainsFunc(stacks[i], func(w uint64) bool { return w == t.java.object || uint32(w) == n || uint32(w>>32) == n })
			}
		}
	}
	return false
}

// javaSeeded is whether a thread was about to give one its first state. Its seed is on
// the way then, and would be the same in every copy.
func (p *process) javaSeeded(threads []thread, stacks [][]uint64) bool {
	return slices.ContainsFunc(p.stateless, func(t target) bool { return p.javaUses(t, threads, stacks) })
}

// workers are the threads that move Java's objects while all others wait. In Java 8
// they have no names, but there its heap says so.
var workers = regexp.MustCompile(`^(VM Thread|(Par )?GC Thread#|GC task thread#|Gang worker#)`)

// idle are the system calls in which they have nothing to do: futex, and what one
// that ends at some time becomes when it was stopped in between.
var idle = map[string][]string{"amd64": {"202", "219"}, "arm64": {"98", "128"}}[runtime.GOARCH]

// moves is whether one of them is at work.
func (p *process) moves() bool {
	if at, known := p.java.at["CollectedHeap::_is_gc_active"]; known {
		if is, err := p.read(p.word(p.java.at["Universe::_collectedHeap"])+at, 1); err == nil && is[0] != 0 {
			return true
		}
	}
	names, _ := filepath.Glob(p.file("task/*/comm"))
	for _, name := range names {
		if comm, err := os.ReadFile(name); err != nil || !workers.Match(comm) {
			continue
		}
		if call, err := os.ReadFile(filepath.Join(filepath.Dir(name), "syscall")); err == nil {
			if number, _, _ := strings.Cut(string(call), " "); !slices.Contains(idle, number) {
				return true
			}
		}
	}
	return false
}
