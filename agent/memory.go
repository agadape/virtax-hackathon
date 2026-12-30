package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

type span struct{ from, to uint64 }

func (s span) has(a uint64) bool { return s.from <= a && a < s.to }

type spans []span // in order

// of is the one that an address is in.
func (s spans) of(a uint64) (span, bool) {
	i := sort.Search(len(s), func(i int) bool { return s[i].to > a })
	if i == len(s) || a < s[i].from {
		return span{}, false
	}
	return s[i], true
}

func (s spans) has(a uint64) bool { _, ok := s.of(a); return ok }

// nature is what the files that a process runs tell of it, whatever it does.
type nature struct {
	node     bool  // it runs a Node that the agent knows
	keys     spans // code: OpenSSL's functions that make keys
	unnamed  spans // code: files with an OpenSSL in them that do not name those
	rust     bool  // some of its code is Rust's
	mixers   spans // code: the functions there that are ChaCha, or like it
	golang   spans // code: the functions that make the next numbers of Go's generators
	numpy    spans // code: the files of numpy's that have one of its newer generators each
	pcg      spans // code: and those of them that are PCG64
	bun      bool  // it runs a Bun that the agent knows
	boring   bool  // some of its code is a BoringSSL's
	java     *hotspot
	chromium bool // some of its code is V8, with all objects in a cage
}

type process struct {
	nature
	pid        int
	inside     uint32 // the pid the program itself sees
	mem        *os.File
	exe        string
	writable   spans    // private and writable: where generators live
	code       spans    // executable and from a file, never made while running
	files      []string // which file each part of the code is from
	offsets    []uint64 // and where it begins there
	made       spans    // executable and made while running
	statics    spans    // writable: what the files' own variables are in
	keeps      []keeping
	cLibraries []cLibrary
	doubts     []error
	javascript bool         // it has V8's Math.random
	unseeded   bool         // what seeds that in every isolate was not found for sure
	making     string       // what it was making when it was stopped
	chacha     bool         // it was making the next bytes of SQLite's ChaCha20
	encrypts   bool         // a BoringSSL was making random bytes, and so its generator was not found
	idle       bool         // none of its threads computed anything when it was stopped
	refilling  bool         // a generator was making its next numbers, and so was not found
	otherNumpy bool         // it has one of numpy's that is no PCG64
	twister    bool         // some of its code may be that of a Mersenne Twister
	twisted    []string     // files that take randomness for nothing else, as far as one sees
	strangers  []string     // variables that may be a library's, with random bytes it keeps ready
	static     bool         // it brings all its code, and nothing shows what that does
	stateless  []target     // generators of Java's that have no state yet
	doubted    atomic.Bool  // it may have a Random of Java's whose state is not where it was
	playing    atomic.Int64 // how many of Java's generators for play it has
	unread     []string     // files it runs code from that cannot be read
	unknown    []string     // and those that take randomness, of which the agent does not know what they do with it
}

// errEnded is of a process that only waits for its parent to ask how it ended.
var errEnded = errors.New("it has ended")

func open(pid int) (*process, error) {
	dir := fmt.Sprintf("/proc/%d", pid)
	maps, err := os.ReadFile(dir + "/maps")
	if err != nil {
		return nil, err
	}
	if len(maps) == 0 {
		if threads, _ := os.ReadDir(dir + "/task"); len(threads) > 1 {
			return nil, errors.New("its first thread has ended and others go on")
		}
		return nil, errEnded
	}
	mem, err := os.OpenFile(dir+"/mem", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	p := &process{pid: pid, mem: mem}
	p.exe, _ = os.Readlink(dir + "/exe")
	for _, line := range strings.Split(string(maps), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		a, b, _ := strings.Cut(f[0], "-")
		from, _ := strconv.ParseUint(a, 16, 64)
		to, _ := strconv.ParseUint(b, 16, 64)
		switch {
		case strings.HasPrefix(f[1], "rw-p"):
			p.writable = append(p.writable, span{from, to})
			// Those that begin as 0 are not in the file, and come right after the others.
			if n := len(p.statics); len(f) > 5 && f[5][0] == '/' || len(f) == 5 && n > 0 && p.statics[n-1].to == from {
				p.statics = append(p.statics, span{from, to})
			}
		case f[1][2] == 'x' && len(f) > 5 && f[5][0] == '/':
			p.code = append(p.code, span{from, to})
			p.files = append(p.files, f[5])
			offset, _ := strconv.ParseUint(f[2], 16, 64)
			p.offsets = append(p.offsets, offset)
		case f[1][2] == 'x':
			p.made = append(p.made, span{from, to})
		}
	}
	status, _ := os.ReadFile(dir + "/status")
	for _, line := range strings.Split(string(status), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "NSpid:" {
			n, _ := strconv.Atoi(f[len(f)-1])
			p.inside = uint32(n)
		}
	}
	return p, nil
}

// file is one of those that the kernel has about it.
func (p *process) file(name string) string { return fmt.Sprintf("/proc/%d/%s", p.pid, name) }

func (p *process) read(at uint64, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := p.mem.ReadAt(b, int64(at))
	return b, err
}

// zero is whether there is something there, and nothing was ever written to it
// but what GCC may put at its beginning when a library is loaded: six words that
// tell where its frames are, the first of them all ones.
func (p *process) zero(s span) bool {
	if s.to <= s.from {
		return false
	}
	b, err := p.read(s.from, int(s.to-s.from))
	rest := bytes.TrimLeft(b, "\x00")
	if len(rest) >= 48 && binary.LittleEndian.Uint64(rest) == math.MaxUint64 && len(b)-len(rest) <= 64 {
		rest = rest[48:]
	}
	return err == nil && len(bytes.Trim(rest, "\x00")) == 0
}

func (p *process) words(at uint64, n int) ([]uint64, error) {
	b, err := p.read(at, n*8)
	w := make([]uint64, n)
	for i := range w {
		w[i] = binary.LittleEndian.Uint64(b[i*8:])
	}
	return w, err
}

const (
	page    = 4096
	chunk   = 1 << 20
	overlap = 2 * page // longer than anything looked for
)

type block struct {
	at    uint64
	words []uint64
	fresh int // words before this one begin here; those after are the next block's too
}

// each gives visit all of these parts of the process's memory that is there,
// block by block, on every processor. Pages never touched are left out.
func (p *process) each(parts spans, visit func(block)) (uint64, error) {
	pagemap, err := os.Open(fmt.Sprintf("/proc/%d/pagemap", p.pid))
	if err != nil {
		return 0, err
	}
	defer pagemap.Close()
	work := make(chan span)
	var read atomic.Uint64
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buffer := make([]uint64, (chunk+overlap)/8)
			raw := unsafe.Slice((*byte)(unsafe.Pointer(&buffer[0])), chunk+overlap)
			there := make([]byte, (chunk+overlap)/page*8)
			for s := range work {
				whole := min(s.to, s.from+chunk+overlap) - s.from
				n, _ := pagemap.ReadAt(there[:whole/page*8], int64(s.from/page*8))
				pages, first := uint64(n/8), uint64(0)
				present := func(i uint64) bool { return i < pages && there[i*8+7]&0xC0 != 0 }
				for first < whole/page && !present(first) {
					first++
				}
				if first == whole/page {
					continue
				}
				for i := uint64(0); i < whole/page; {
					j := i
					for j < whole/page && present(j) == present(i) {
						j++
					}
					if present(i) {
						k, _ := p.mem.ReadAt(raw[i*page:j*page], int64(s.from+i*page))
						clear(raw[i*page+uint64(k) : j*page])
						read.Add(uint64(k))
					} else {
						clear(raw[i*page : j*page])
					}
					i = j
				}
				visit(block{s.from, buffer[:whole/8], int(min(chunk, whole) / 8)})
			}
		}()
	}
	for _, s := range parts {
		for at := s.from; at < s.to; at += chunk {
			work <- span{at, s.to}
		}
	}
	close(work)
	wg.Wait()
	return read.Load(), nil
}
