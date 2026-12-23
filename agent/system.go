package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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
	var inside []int
	for time.Now().Before(deadline) {
		moved := 0
		for _, pid := range applicationPids() {
			if slices.Contains(inside, pid) {
				continue
			}
			err := os.WriteFile(group+"/cgroup.procs", []byte(strconv.Itoa(pid)), 0)
			if err != nil && !errors.Is(err, syscall.ESRCH) {
				return nil, fmt.Errorf("moving process %d: %w", pid, err)
			}
			if err == nil {
				inside = append(inside, pid)
				moved++
			}
		}
		if moved == 0 && (len(inside) == 0 || frozen()) {
			return inside, nil
		}
		time.Sleep(200 * time.Microsecond)
	}
	return nil, errors.New("it did not come to rest in time")
}

// computing counts each process's threads that were stopped while they computed,
// or while they took random bytes from the kernel, not while they waited for
// something else. One of them may be in the middle of making numbers.
func computing(pids []int) map[int]int {
	n := map[int]int{}
	getrandom := map[string]string{"amd64": "318", "arm64": "278"}[runtime.GOARCH]
	for _, pid := range pids {
		threads, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/syscall", pid))
		for _, thread := range threads {
			// The system call it is in, or -1 and where its stack and its code are:
			// nowhere, for one that has ended.
			b, err := os.ReadFile(thread)
			if f := strings.Fields(string(b)); err == nil && len(f) > 0 &&
				(f[0] == "running" || f[0] == getrandom || f[0] == "-1" && f[len(f)-1] != "0x0") {
				n[pid]++
			}
		}
	}
	return n
}

// settle freezes the application, and tries again for a while when that stopped
// a thread in the middle of its work. Most programs soon wait for something.
func settle(deadline time.Time) (pids []int, busy map[int]int, err error) {
	for give := time.Now().Add(settleBudget); ; time.Sleep(time.Millisecond) {
		if pids, err = freeze(deadline); err != nil {
			return
		}
		if busy = computing(pids); len(busy) == 0 || time.Now().After(give) {
			return
		}
		if err = thaw(); err != nil {
			return
		}
	}
}

// kernelLog calls visit with the sequence number and text of each message of
// the kernel's own. What a program writes there is marked as a program's.
func kernelLog(visit func(sequence uint64, text []byte)) error {
	fd, err := syscall.Open("/dev/kmsg", syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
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

// generation is the id virtax gives a machine's memory, and changes in a copy
// before any of its processors runs: 16 bytes at a fixed place on x86-64
// (worker/vmm/src/vm/arch/x86_64/layout.rs). Empty when it cannot be read.
func generation() string {
	if runtime.GOARCH != "amd64" {
		return ""
	}
	f, err := os.Open("/dev/mem")
	if err != nil {
		return ""
	}
	defer f.Close()
	id := make([]byte, 16)
	if _, err := f.ReadAt(id, 0xd1000); err != nil || bytes.Equal(id, make([]byte, 16)) {
		return ""
	}
	return string(id)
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
	goText      = []byte("\xff Go buildinf:")
)

// The versions whose memory the agent knows, each tried on real machines.
var knownNode = []string{"20", "22", "24", "26"}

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
	if m := first("OpenSSL ", cousinText); m != nil {
		add(m[1], false)
	}
	if m := first("LibreSSL ", libreText); m != nil {
		add(m[0], false)
	}
	if m := first("nodejs.org/", nodeText); m != nil {
		add(append([]byte("Node "), m[1]...), slices.Contains(knownNode, string(m[1])))
	}
	if bytes.Contains(whole, goText) { // its crypto/rand asks the kernel each time
		found = append(found, maker{"Go's math/rand", playful})
	}
	return
}

// makersNamed are those known by the name of a file.
var makersNamed = []struct {
	file *regexp.Regexp
	maker
}{
	{regexp.MustCompile(`/bun$`), maker{"Bun", secret}},
	{regexp.MustCompile(`/deno$`), maker{"Deno", secret}},
	{regexp.MustCompile(`/libjvm\.so`), maker{"Java", secret}},
	{regexp.MustCompile(`/libgcrypt[.-]`), maker{"libgcrypt", secret}},
	{regexp.MustCompile(`/libgnutls[.-]`), maker{"GnuTLS", secret}},
	{regexp.MustCompile(`/lib(softokn|freebl)`), maker{"NSS", secret}},
	{regexp.MustCompile(`/lib(mbedcrypto|tfpsacrypto)[.-]`), maker{"Mbed TLS", secret}},
	{regexp.MustCompile(`/libwolfssl[.-]`), maker{"wolfSSL", secret}},
	{regexp.MustCompile(`/numpy/random/`), maker{"numpy.random", playful}},
	{regexp.MustCompile(`/libruby[.-]|/ruby[\d.]*$`), maker{"Ruby's Random", playful}},
	{regexp.MustCompile(`/(lib)?php[\d.]*(-fpm|-cgi|\.so)?$`), maker{"PHP's mt_rand", playful}},
	{regexp.MustCompile(`/beam\.smp$`), maker{"Erlang's rand", playful}},
	{regexp.MustCompile(`/(lib)?python3\.\d+(\.so[\d.]*)?$`), maker{"Python's random", repaired}},
	{regexp.MustCompile(`/(lib)?python3\.\d+t`), maker{"the random of a Python without its lock", playful}},
}

// quiet are programs that make no random numbers for anyone.
var quiet = regexp.MustCompile(`/(busybox|dash|bash|sh|sleep|cat|tail|tee|tini(-static)?|dumb-init|docker-init|catatonit|gosu|su-exec)$`)

// makers are all in the files the process runs code from.
func (g *guard) makers(p *process) (all []maker) {
	for _, file := range p.files {
		for _, n := range makersNamed {
			if n.file.MatchString(file) {
				all = append(all, n.maker)
			}
		}
		path := fmt.Sprintf("/proc/%d/root%s", p.pid, file)
		info, err := os.Stat(path)
		if err != nil {
			p.unread = append(p.unread, file)
			continue
		}
		key := fmt.Sprint(file, info.Size(), info.ModTime().UnixNano())
		g.libraryMu.Lock()
		found, known := g.libraries[key]
		g.libraryMu.Unlock()
		if !known {
			if found, err = readMakers(path, info.Size()); err != nil {
				p.unread = append(p.unread, file)
				continue
			}
			g.libraryMu.Lock()
			g.libraries[key] = found
			g.libraryMu.Unlock()
		}
		all = append(all, found...)
	}
	return
}

func readMakers(path string, size int64) ([]maker, error) {
	f, err := os.Open(path)
	if err != nil || size == 0 {
		return nil, err
	}
	defer f.Close()
	whole, err := syscall.Mmap(int(f.Fd()), 0, int(size), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return nil, err
	}
	defer syscall.Munmap(whole)
	return makersIn(whole), nil
}

// learnMakers reads the application's files ahead, so that a capture need not wait for it.
func (g *guard) learnMakers() {
	for ; ; time.Sleep(time.Second) {
		for _, pid := range applicationPids() {
			if p, err := open(pid); err == nil {
				g.makers(p)
				p.mem.Close()
			}
		}
	}
}

// judge refuses makers of secrets that the agent does not know, and warns of
// others. It answers what the agent knows there, and whether it is sure of all.
func (g *guard) judge(p *process) (knows map[string]bool, sure bool) {
	knows = map[string]bool{}
	all := g.makers(p)
	for i, m := range all {
		if slices.Contains(all[:i], m) {
			continue
		}
		switch m.is {
		case secret:
			g.refuse("process %d has %s, whose generators the agent does not know", p.pid, m.name)
		case playful:
			g.warn("process %d: %s is not repaired", p.pid, m.name)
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
	return knows, len(all) > 0 || quiet.MatchString(p.exe)
}
