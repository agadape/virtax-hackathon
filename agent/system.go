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

var opensslVersion = regexp.MustCompile(`^OpenSSL (\d+)\.(\d+)\.\d+[a-z+]* +\d`)

// versionIn finds the version text OpenSSL builds into the file that holds it.
func versionIn(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return ""
	}
	whole, err := syscall.Mmap(int(f.Fd()), 0, int(info.Size()), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return ""
	}
	defer syscall.Munmap(whole)
	for b := whole; ; {
		i := bytes.Index(b, []byte("OpenSSL "))
		if i < 0 {
			return ""
		}
		if m := opensslVersion.Find(b[i:min(i+64, len(b))]); m != nil {
			return strings.TrimRight(string(m[:len(m)-1]), " ")
		}
		b = b[i+8:]
	}
}

// openssl is the version of OpenSSL in each file the process runs code from
// that could hold one: the program itself, or a libcrypto.
func (g *guard) openssl(p *process) (versions []string) {
	for _, file := range p.files {
		if file != p.exe && !strings.Contains(filepath.Base(file), "libcrypto") {
			continue
		}
		whole := fmt.Sprintf("/proc/%d/root%s", p.pid, file)
		info, err := os.Stat(whole)
		if err != nil {
			continue
		}
		key := fmt.Sprint(file, info.Size(), info.ModTime())
		g.libraryMu.Lock()
		version, known := g.libraries[key]
		g.libraryMu.Unlock()
		if !known {
			version = versionIn(whole)
			g.libraryMu.Lock()
			g.libraries[key] = version
			g.libraryMu.Unlock()
		}
		if version != "" {
			versions = append(versions, version)
		}
	}
	return
}

// learnLibraries reads the application's files ahead, so that a capture need not wait for it.
func (g *guard) learnLibraries() {
	for ; ; time.Sleep(time.Second) {
		for _, pid := range applicationPids() {
			if p, err := open(pid); err == nil {
				g.openssl(p)
				p.mem.Close()
			}
		}
	}
}

// judgeLibraries refuses an OpenSSL whose memory the agent does not know, and
// says whether there is one that it does.
func (g *guard) judgeLibraries(p *process) (supported bool) {
	versions := g.openssl(p)
	for _, v := range versions {
		if !slices.Contains(g.report.Libraries, v) {
			g.report.Libraries = append(g.report.Libraries, v)
		}
		m := opensslVersion.FindStringSubmatch(v + " 0")
		minor, _ := strconv.Atoi(m[2])
		if m[1] != "3" || minor > 5 {
			g.refuse("process %d uses %s, whose generators the agent does not know", p.pid, v)
			continue
		}
		supported = true
	}
	return
}
