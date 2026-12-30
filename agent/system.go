package main

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	hierarchy = "/run/forkaudit-cgroup"
	group     = hierarchy + "/application"
)

// applicationPids are the processes outside this one's pid namespace: init and
// the guest services share one, and the machine's own program has another.
func applicationPids() (pids []int) {
	own, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return nil
	}
	all, _ := filepath.Glob("/proc/[0-9]*")
	for _, dir := range all {
		if ns, err := os.Readlink(dir + "/ns/pid"); err == nil && ns != own {
			pid, _ := strconv.Atoi(filepath.Base(dir))
			pids = append(pids, pid)
		}
	}
	return pids
}

func frozen() bool {
	b, _ := os.ReadFile(group + "/cgroup.events")
	return bytes.Contains(b, []byte("frozen 1"))
}

func thaw() error { return os.WriteFile(group+"/cgroup.freeze", []byte("0"), 0) }

// freeze stops every process of the application. A process that is made while
// others are moved is found by looking again until nothing is outside.
func freeze(deadline time.Time) ([]int, error) {
	if _, err := os.Stat(hierarchy + "/cgroup.procs"); err != nil {
		os.MkdirAll(hierarchy, 0o755)
		if err := syscall.Mount("cgroup2", hierarchy, "cgroup2", 0, ""); err != nil {
			return nil, fmt.Errorf("mounting cgroup2: %w", err)
		}
	}
	if err := os.Mkdir(group, 0o755); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err := os.WriteFile(group+"/cgroup.freeze", []byte("1"), 0); err != nil {
		return nil, err
	}
	var moved []int // one that has ended, and waits for its parent, is never inside
	for ; time.Now().Before(deadline); time.Sleep(200 * time.Microsecond) {
		still := frozen()
		members, err := os.ReadFile(group + "/cgroup.procs")
		if err != nil {
			return nil, err
		}
		var inside []int
		for _, member := range strings.Fields(string(members)) {
			pid, _ := strconv.Atoi(member)
			inside = append(inside, pid)
		}
		all := true
		for _, pid := range applicationPids() {
			if slices.Contains(inside, pid) || slices.Contains(moved, pid) {
				continue
			}
			err := os.WriteFile(group+"/cgroup.procs", []byte(strconv.Itoa(pid)), 0)
			if err != nil && !errors.Is(err, syscall.ESRCH) {
				return nil, fmt.Errorf("moving process %d: %w", pid, err)
			}
			moved, all = append(moved, pid), false
		}
		if all && (still || len(inside) == 0) {
			return inside, nil
		}
	}
	return nil, errors.New("it did not come to rest in time")
}

var kmsg = "/dev/kmsg" // a test has a file of its own

// kernelLog calls visit with the sequence number and text of each message of
// the kernel's own. What a program writes there is marked as a program's.
func kernelLog(visit func(sequence uint64, text []byte)) error {
	fd, err := syscall.Open(kmsg, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	buf := make([]byte, 8192)
	for {
		n, err := syscall.Read(fd, buf)
		switch {
		case err == syscall.EPIPE || err == syscall.EINTR: // overwritten while read: go on with the oldest left
			continue
		case err == syscall.EAGAIN || n == 0:
			return nil
		case err != nil:
			return err
		}
		head, text, _ := bytes.Cut(buf[:n], []byte(";"))
		if f := bytes.Split(head, []byte(",")); len(f) > 1 {
			priority, err := strconv.ParseUint(string(f[0]), 10, 64)
			sequence, _ := strconv.ParseUint(string(f[1]), 10, 64)
			if err == nil && priority>>3 == 0 {
				visit(sequence, text)
			}
		}
	}
}

func lastKernelMessage() (last uint64, err error) {
	err = kernelLog(func(s uint64, _ []byte) { last = max(last, s) })
	return
}

// reseededSince is whether the kernel has, after message `mark`, said that it
// was copied and took fresh randomness.
func reseededSince(mark uint64) (seen bool, err error) {
	err = kernelLog(func(s uint64, text []byte) {
		seen = seen || s > mark && bytes.HasPrefix(text, []byte("random: crng reseeded due to virtual machine fork"))
	})
	return
}

func waitForReseed(mark uint64, deadline time.Time) error {
	for {
		seen, err := reseededSince(mark)
		if err != nil {
			return fmt.Errorf("the kernel log cannot be read: %w", err)
		}
		if seen {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the kernel did not say that it reseeded after the copy")
		}
		time.Sleep(500 * time.Microsecond)
	}
}

// maker is code that makes random numbers from memory of its own.
type maker struct {
	name string
	is   standing
}

type standing int

const (
	repaired standing = iota // the agent knows it
	secret                   // it makes keys and tokens, and the agent does not know how it keeps them
	playful                  // the agent does not know it, and nobody should take secrets from it
)

var (
	opensslText = regexp.MustCompile(`^OpenSSL (\d+)\.(\d+)\.\d+[a-z+]* +\d`) // the day it was made follows
	cousinText  = regexp.MustCompile(`^OpenSSL \d+\.\d+\.\d+ \(compatible; ([\w-]+)`)
	libreText   = regexp.MustCompile(`^LibreSSL \d+\.\d+`)
	nodeText    = regexp.MustCompile(`^nodejs\.org/download/release/v(\d+)\.`)
	randText    = regexp.MustCompile(`^/rand-0\.(\d+)\.\d+[^/]{0,30}/src/`) // where the compiler found what may fail there
	sqliteText  = regexp.MustCompile(`^(20\d\d-\d\d-\d\d) \d\d:\d\d:\d\d [0-9a-f]{40}`)
	goText      = []byte("\xff Go buildinf:")
)

// The versions whose memory the agent knows, each tried on real machines.
var knownNode = []string{"20", "22", "24", "26"}

// rustPlays are generators of Rust's that are not for secrets, by the two numbers that
// each has in its code: fastrand now and before 2.1, and the SmallRng of rand 0.7.
// Those of fastrand are from rapidhash and wyhash, which make sums and nothing
// random, and have a third.
var rustPlays = []struct {
	name    string
	numbers [2]uint64
	third   uint64
}{
	{"Rust's fastrand", [2]uint64{0x2D358DCCAA6C78A5, 0x8BB84B93962EACC9}, 0x4B33A62ED433D4A3},
	{"Rust's fastrand", [2]uint64{0xA0761D6478BD642F, 0xE7037ED1A0B428DB}, 0x8EBC6AF09C88C6E3},
	{"Rust's SmallRng", [2]uint64{0x4385DF649FCCF645, 0x2360ED051FC65DA4}, 0},
}

// playsIn are those of them in a file of Rust's.
func playsIn(whole []byte) (names []string) {
	has := func(n uint64) bool { return bytes.Contains(whole, binary.LittleEndian.AppendUint64(nil, n)) }
	for _, play := range rustPlays {
		if has(play.numbers[0]) && has(play.numbers[1]) && (play.third == 0 || !has(play.third) || bytes.Contains(whole, []byte("fastrand"))) {
			names = append(names, play.name)
		}
	}
	return
}

// xoshiro is whether code turns and moves words of 64 bits by 23, 17 and 45 bits to
// the left, close to each other. So does the SmallRng since then.
func xoshiro(code []byte) bool {
	const close = 96
	last := [3]int{-close, -2 * close, -3 * close}
	for i := 0; i+2 < len(code); i++ {
		if code[i] != 0xC1 {
			continue
		}
		switch kind := code[i+1] &^ 7; {
		case kind == 0xC0 && code[i+2] == 23: // rol
			last[0] = i
		case kind == 0xE0 && code[i+2] == 17: // shl
			last[1] = i
		case kind == 0xC0 && code[i+2] == 45, kind == 0xC8 && code[i+2] == 64-45: // rol, ror
			last[2] = i
		default:
			continue
		}
		if slices.Max(last[:])-slices.Min(last[:]) < close {
			return true
		}
	}
	return false
}

// isRust is whether a file has code of Rust's standard library, by the texts that
// tell where in it something failed.
func isRust(whole []byte) bool {
	return slices.ContainsFunc([]string{"library/core/src/", "library/std/src/", "library/alloc/src/"}, func(s string) bool { return bytes.Contains(whole, []byte(s)) })
}

// makersIn finds the makers of random numbers in a file by the texts they carry.
func makersIn(whole []byte) (found []maker) {
	add := func(name []byte, known bool) {
		m := maker{strings.TrimRight(string(name), " "), secret}
		if known {
			m.is = repaired
		}
		found = append(found, m)
	}
	// first finds the first place where a text begins with the word and matches.
	first := func(word string, text *regexp.Regexp) [][]byte {
		for b := whole; ; {
			i := bytes.Index(b, []byte(word))
			if i < 0 {
				return nil
			}
			if m := text.FindSubmatch(b[i:min(i+80, len(b))]); m != nil {
				return m
			}
			b = b[i+len(word):]
		}
	}
	if m := first("OpenSSL ", opensslText); m != nil {
		minor, _ := strconv.Atoi(string(m[2]))
		add(m[0][:len(m[0])-1], string(m[1]) == "3" || string(m[1]) == "4" && minor <= 1)
	}
	boring := len(found) == 0 && isBoring(whole)
	if boring {
		add([]byte("BoringSSL"), true)
	}
	if m := first("OpenSSL ", cousinText); m != nil && !(boring && string(m[1]) == "BoringSSL") {
		add(m[1], false)
	}
	if m := first("LibreSSL ", libreText); m != nil {
		add(m[0], false)
	}
	if m := first("nodejs.org/", nodeText); m != nil {
		add(append([]byte("Node "), m[1]...), slices.Contains(knownNode, string(m[1])))
	}
	if bytes.Contains(whole, []byte("SQLite format 3\x00")) {
		if m := first("20", sqliteText); m != nil {
			found = append(found, maker{"SQLite of " + string(m[1]), playful})
			if string(m[1]) >= "2022-08-17" { // since then it uses ChaCha20
				found[len(found)-1].is = repaired
			}
		}
	}
	for b, known := whole, map[string]bool{}; ; { // a program may have several versions
		i := bytes.Index(b, []byte("/rand-0."))
		if i < 0 {
			break
		}
		if m := randText.FindSubmatch(b[i:min(i+80, len(b))]); m != nil && !known[string(m[1])] {
			known[string(m[1])] = true
			minor, _ := strconv.Atoi(string(m[1]))
			found = append(found, maker{"Rust's rand 0." + string(m[1]), playful})
			if minor >= 7 && minor <= 10 {
				found[len(found)-1].is = repaired
			}
		}
		b = b[i+8:]
	}
	return
}

var python = regexp.MustCompile(`/(lib)?python3\.\d+(\.so[\d.]*)?$`)

// makersNamed are those known by the name of a file.
var makersNamed = []struct {
	file *regexp.Regexp
	maker
}{
	{regexp.MustCompile(`/deno$`), maker{"Deno", secret}},
	{regexp.MustCompile(`/libgcrypt[.-]`), maker{"libgcrypt", secret}},
	{gnuTLS, maker{"GnuTLS", secret}},
	{regexp.MustCompile(`/lib(softokn|freebl)`), maker{"NSS", secret}},
	{regexp.MustCompile(`/lib(mbedcrypto|tfpsacrypto)[.-]`), maker{"Mbed TLS", secret}},
	{regexp.MustCompile(`/libwolfssl[.-]`), maker{"wolfSSL", secret}},
	{regexp.MustCompile(`/mongo[ds]$`), maker{"MongoDB's SecureRandom", secret}},
	{regexp.MustCompile(`/numpy/random/`), maker{"numpy's random", repaired}},
	{regexp.MustCompile(`/libruby[.-]|/ruby[\d.]*$`), maker{"Ruby's Random", repaired}},
	{regexp.MustCompile(`/beam\.smp$`), maker{"Erlang's rand", playful}},
	{regexp.MustCompile(`/libcoreclr\.so$`), maker{".NET's Random", playful}},
	{python, maker{"Python's random", repaired}},
	{regexp.MustCompile(`/(lib)?python3\.\d+t`), maker{"the random of a Python without its lock", playful}},
}

// quiet are programs that make no random numbers for anyone.
var quiet = regexp.MustCompile(`/(busybox|dash|bash|sh|sleep|cat|tail|tee|coreutils|tini(-static)?|dumb-init|docker-init|catatonit|gosu|su-exec)$`)

// signs are what a file has that takes randomness by itself, and so may keep some.
// GMP keeps none itself: who calls it has the generator that gmp_randinit made. The
// random_device is that of C++. OpenSSL has names that end so too.
var signs = append(slices.Clone(kernels), "arc4random", "13random_device", "random_device::", "gmp_randinit")

// kernels are those of them that ask the kernel. All of Rust does, for how it sorts
// its tables. What keeps more there has a name of its own.
var kernels = []string{"/dev/urandom", "/dev/random", "getrandom", "getentropy"}

const aTwister = "a Mersenne Twister" // as a sign

// twisters are the numbers that a Mersenne Twister has in its code, of 32 and of 64
// bits. C++ puts one into every program that uses it, where it has no name.
var twisters = [][]uint32{{0x9908B0DF, 0x9D2C5680, 0xEFC60000}, {0xA96619E9, 0xB5026F5A}}

// understood are files that take randomness, and either keep nothing of it that
// a copy could give again or keep what the agent finds. Of the libraries each asks the
// kernel anew every time, or the C library's rand(), by its source.
var understood = regexp.MustCompile(`/(ld-(musl|linux)[\w.-]*|libc\.(so\.6|musl-[\w.-]+)|libc-2[\d.]+\.so|lib(resolv|crypt|curl(-gnutls)?|systemd|udev|pam|audit|stdc\+\+|c\+\+|crypto|ssl|uuid|expat|gmp|sodium|zip|rtmp|nspr4|dbus-1|Xdmcp|mount|blkid|m|System\.Native|coreclr|boost_filesystem[\w-]*)\.so[\w.]*|redistimeseries\.so|mysqld|mariadbd)$|/python3\.\d+/lib-dynload/|/cryptography/hazmat/bindings/_rust`)

// libapr keeps a generator for Apache's web server. Tomcat uses it only to connect.
var libapr = regexp.MustCompile(`/libapr-1\.so`)

// glib has a Mersenne Twister of its own, which is found in whichever way it was seeded.
var glib = regexp.MustCompile(`/libglib-2\.0\.so`)

// starting are libraries that set variables of their own before they take any
// randomness. Many programs bring them along and never use them.
var starting = regexp.MustCompile(`/lib(gcrypt|sasl2|k5crypto|bsd)[.-]`)

// gnuTLS begins when it is loaded, but lists the generators it has made.
var gnuTLS = regexp.MustCompile(`/libgnutls[.-]`)

// library is what the agent knows of a file.
type library struct {
	makers    []maker
	code      []part          // which parts of it are code
	functions map[string]span // where those are that it looks for, by name
	variables span            // where its variables are
	zeros     span            // and those of them that begin as 0
	takes     string          // the sign that it takes randomness
	uses      bool            // OpenSSL's
	unnamed   bool            // it has an OpenSSL in it, and does not name what makes keys
	static    bool            // it brings all its code
	rust      bool
	bun       string // the version of a Bun that the agent knows
	twister   bool   // it has the numbers of a Mersenne Twister in it
	v8        bool
	golang    span   // in Go's: the function that makes the next numbers of its generators
	mixers    []span // in Rust's: the functions that are ChaCha, or like it
}

// makesKeys are OpenSSL's functions that make keys, or the primes for them. Each
// calls the next, but a compiler may put a copy of one into another: in Node 20
// to 24 EVP_PKEY_keygen never calls EVP_PKEY_generate.
var makesKeys = []string{
	"EVP_PKEY_generate", "EVP_PKEY_keygen", "EVP_PKEY_Q_keygen", "RSA_generate_key_ex", "RSA_generate_multi_prime_key",
	"EC_KEY_generate_key", "DH_generate_key", "BN_generate_prime_ex", "BN_generate_prime_ex2",
}

func isOpenSSL(m maker) bool { return strings.HasPrefix(m.name, "OpenSSL") }

// makers are all in the files the process runs code from.
func (g *guard) makers(p *process) (all []maker) {
	inJava := slices.ContainsFunc(p.files, java.MatchString)
	for i, file := range p.files {
		from := len(all)
		for _, n := range makersNamed {
			if n.file.MatchString(file) {
				all = append(all, n.maker)
			}
		}
		// The file itself, also when it is gone or out of the program's own sight.
		path := fmt.Sprintf("/proc/%d/map_files/%x-%x", p.pid, p.code[i].from, p.code[i].to)
		info, err := os.Stat(path)
		if err != nil {
			path = fmt.Sprintf("/proc/%d/root%s", p.pid, file)
			info, err = os.Stat(path)
		}
		if err != nil {
			p.unread = append(p.unread, file)
			continue
		}
		if hollow(path) { // what .NET writes the code into that it makes
			continue
		}
		key := fmt.Sprint(file, info.Size(), info.ModTime().UnixNano())
		g.libraryMu.Lock()
		found, known := g.libraries[key]
		g.libraryMu.Unlock()
		if !known {
			if found, err = readLibrary(path, info.Size()); err != nil {
				p.unread = append(p.unread, file)
				continue
			}
			g.libraryMu.Lock()
			g.libraries[key] = found
			g.libraryMu.Unlock()
		}
		by := found.moved(p.offsets[i], p.code[i].from)
		in := func(s span) span { return span{s.from + by, s.to + by} }
		if starting.MatchString(file) && p.zero(in(found.zeros)) || gnuTLS.MatchString(file) && p.empty(in(found.variables), p.code[i]) {
			all = all[:from] // it has not begun, and so keeps nothing
			continue
		}
		switch {
		case bun.MatchString(file) && found.bun != "": // its BoringSSL is known too
			p.bun, p.boring = true, true
			all = append(all, maker{"Bun " + found.bun, repaired}, maker{"Bun's Math.random", playful})
			for _, m := range found.makers { // it says that it is a Node, for what asks for one
				if m.name != "BoringSSL" && !strings.HasPrefix(m.name, "Node ") {
					all = append(all, m)
				}
			}
			continue
		case bun.MatchString(file):
			all = append(all, maker{"Bun", secret})
		}
		named := len(all) > from // and then it is that one's
		for _, m := range found.makers {
			if m.name == "BoringSSL" && named && m.is == repaired {
				continue
			}
			if m.name == "BoringSSL" && m.is == repaired {
				p.boring = true
				p.unnamed = append(p.unnamed, p.code[i])
			}
			all = append(all, m)
		}
		if java.MatchString(file) && p.java == nil {
			told, err := p.javaTold(in(found.functions[tables[0]]).from, in(found.functions[tables[1]]).from)
			if err != nil {
				all = append(all, maker{fmt.Sprintf("a Java the agent cannot read (%v)", err), secret})
				continue
			}
			p.java = told
			p.unknown = append(p.unknown, told.foreign...)
			all = append(all, maker{"Java " + told.version, repaired})
			if told.plays == nil {
				all = append(all, maker{"what Java keeps in Random, Math.random and ThreadLocalRandom", playful})
			}
		}
		for _, name := range makesKeys {
			if keys := in(found.functions[name]); keys.to > keys.from && p.code[i].has(keys.from) {
				p.keys = append(p.keys, keys)
			}
		}
		if c := (cLibrary{glibc.MatchString(file), in(found.functions["random"]), in(found.functions["rand"]), in(found.variables)}); (c.glibc || musl.MatchString(file)) && !slices.Contains(p.cLibraries, c) {
			p.cLibraries = append(p.cLibraries, c)
		}
		if found.unnamed {
			p.unnamed = append(p.unnamed, p.code[i])
		}
		p.rust = p.rust || found.rust
		p.chromium = p.chromium || found.v8 && !slices.ContainsFunc(found.makers, func(m maker) bool { return strings.HasPrefix(m.name, "Node ") })
		for _, s := range found.mixers {
			p.mixers = append(p.mixers, in(s))
		}
		if s := in(found.golang); found.golang.to > 0 && p.code[i].has(s.from) {
			p.golang = append(p.golang, s)
		}
		if m := numpyFile.FindStringSubmatch(file); m != nil {
			p.numpy = append(p.numpy, p.code[i])
			if m[1] == "pcg64" {
				p.pcg = append(p.pcg, p.code[i])
			}
		}
		clear := understood.MatchString(file) || quiet.MatchString(file) || inJava && libapr.MatchString(file) || found.twister && glib.MatchString(file) ||
			!found.rust && slices.ContainsFunc(all[from:], func(m maker) bool { return !isOpenSSL(m) })
		for _, k := range keepers {
			if code := in(found.functions[k.named]); k.file.MatchString(file) {
				clear = true
				if code.to > code.from && p.code[i].has(code.from) {
					keeps := keeping{keeper: k, code: code, variables: in(found.variables)}
					if table := found.functions[phpTable]; table.to > 0 {
						keeps.table = in(table)
					}
					p.keeps = append(p.keeps, keeps)
				} else if k.kind == kindPHP && (code.to == code.from || !p.code.has(code.from)) { // a PHP with threads, or all in one file
					all = append(all, maker{"PHP's lcg_value()", playful})
				}
			}
		}
		p.twister = p.twister || found.twister && !python.MatchString(file) // Python's is known by its type
		if !clear && found.takes == aTwister {
			p.twisted = append(p.twisted, filepath.Base(file))
			clear = true
		}
		if !clear && (found.takes != "" || found.uses && file == p.exe) {
			p.unknown = append(p.unknown, filepath.Base(file))
		}
		p.static = p.static || found.static && file == p.exe
	}
	for _, s := range []spans{p.keys, p.mixers, p.golang, p.numpy, p.pcg} {
		slices.SortFunc(s, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	}
	return
}

// mostFile is the size of the longest file the agent looks into.
const mostFile = 4 << 30

// hollow is whether a file is in memory and most of it was never written. .NET makes
// one as long as all of the memory there is. Each page of it that is read is there from
// then on, so whoever reads it whole takes the memory from everyone.
func hollow(path string) bool {
	var on syscall.Statfs_t
	var file syscall.Stat_t
	if syscall.Statfs(path, &on) != nil || syscall.Stat(path, &file) != nil {
		return false
	}
	return on.Type == 0x01021994 && file.Blocks*512 < file.Size/2
}

func readLibrary(path string, size int64) (l library, err error) {
	f, err := os.Open(path)
	if err != nil || size == 0 {
		return l, err
	}
	defer f.Close()
	if size > mostFile {
		return l, errors.New("it is too long")
	}
	whole, err := syscall.Mmap(int(f.Fd()), 0, int(size), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return l, err
	}
	defer syscall.Munmap(whole)
	// It may not be what it says it is, or become shorter meanwhile.
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		if failed := recover(); failed != nil {
			err = fmt.Errorf("%v", failed)
		}
	}()
	l.makers = makersIn(whole)
	names := append(slices.Clone(makesKeys), "random", "rand")
	for _, k := range keepers {
		names = append(names, k.named)
	}
	l.functions, l.variables, l.zeros, l.code, l.static = exported(whole, names...)
	if bytes.Contains(whole, []byte("BUN_INSPECT")) {
		l.bun = bunIn(whole)
	}
	golang, makes := golangIn(whole)
	l.makers = append(l.makers, golang...)
	for _, c := range l.code {
		if makes.to > 0 && (span{c.from, c.from + c.size}).has(makes.from) {
			l.golang = span{makes.from + c.more, makes.to + c.more}
		}
	}
	isNode := slices.ContainsFunc(l.makers, func(m maker) bool { return strings.HasPrefix(m.name, "Node ") })
	if l.rust = !isNode && isRust(whole); l.rust { // Node has some of Rust for its dates, and nothing random in that
		l.mixers = mixers(whole)
		for _, name := range playsIn(whole) {
			l.makers = append(l.makers, maker{name, playful})
		}
		if slices.ContainsFunc(l.code, func(c part) bool { return xoshiro(whole[c.from:min(c.from+c.size, uint64(len(whole)))]) }) {
			l.makers = append(l.makers, maker{"Rust's SmallRng", playful})
		}
	}
	for _, sign := range signs {
		if l.takes == "" && !(l.rust && slices.Contains(kernels, sign)) && bytes.Contains(whole, []byte(sign)) {
			l.takes = sign
		}
	}
	l.v8 = bytes.Contains(whole, []byte("Cannot create a handle without a HandleScope"))
	if l.twister = isTwister(whole); l.takes == "" && l.twister {
		l.takes = aTwister
	}
	// What Rust makes of such bytes is in rand too, and AWS's kind of OpenSSL takes new ones each time.
	l.uses = !l.rust && (bytes.Contains(whole, []byte("RAND_bytes")) || bytes.Contains(whole, []byte("RAND_priv_bytes")))
	_, named := l.functions[makesKeys[0]]
	l.unnamed = !named && bytes.Contains(whole, []byte("CTR-DRBG")) && slices.ContainsFunc(l.makers, isOpenSSL)
	return l, nil
}

// learnMakers reads the application's files ahead, so that a capture need not wait for it.
func (g *guard) learnMakers() {
	defer func() { recover() }() // what fails here fails again when a snapshot is taken, and is told then
	for _, pid := range applicationPids() {
		if p, err := open(pid); err == nil {
			g.makers(p)
			p.mem.Close()
		}
	}
}

// judge refuses makers of secrets that the agent does not know, and warns of
// others. It answers what the agent knows there, and whether it is sure of all.
func (g *guard) judge(p *process) (knows map[string]bool, sure bool) {
	knows = map[string]bool{}
	all := g.makers(p)
	still := quiet.MatchString(p.exe)
	if still { // it may be written in Rust all the same, as Ubuntu's sleep
		p.unknown = nil
	}
	for i, m := range all {
		if slices.Contains(all[:i], m) || still && m.is == playful {
			continue
		}
		switch m.is {
		case secret:
			g.refuse("process %d (%s) has %s, whose generators the agent does not know", p.pid, filepath.Base(p.exe), m.name)
		case playful:
			g.warn("process %d (%s): %s is not repaired", p.pid, filepath.Base(p.exe), m.name)
		case repaired:
			kind, _, _ := strings.Cut(m.name, " ")
			knows[kind] = true
			if !slices.Contains(g.report.Libraries, m.name) {
				g.report.Libraries = append(g.report.Libraries, m.name)
			}
		}
	}
	for _, file := range p.unread {
		g.warn("process %d runs code from %s, which cannot be read", p.pid, file)
	}
	if len(p.unknown) > 0 {
		slices.Sort(p.unknown)
		g.warn("process %d (%s): the agent does not know what %s may keep of the randomness taken", p.pid, filepath.Base(p.exe), strings.Join(slices.Compact(p.unknown), ", "))
	}
	p.node = knows["Node"]
	return knows, len(all)+len(p.unknown)+len(p.twisted) > 0 || p.rust || !p.static || still
}
