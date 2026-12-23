package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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

type process struct {
	pid        int
	inside     uint32 // the pid the program itself sees
	mem        *os.File
	exe        string
	writable   spans    // private and writable: where generators live
	code       spans    // executable and from a file, never made while running
	files      []string // which file each part of the code is from
	offsets    []uint64 // and where it begins there
	made       spans    // executable and made while running
	keys       spans    // code: OpenSSL's function that makes keys
	doubts     []error
	node       bool     // it runs a Node that the agent knows
	javascript bool     // it has V8's Math.random
	unseeded   bool     // what seeds that in every isolate was not found for sure
	making     string   // what it was making when it was stopped
	unread     []string // files it runs code from that cannot be read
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

func (p *process) read(at uint64, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := p.mem.ReadAt(b, int64(at))
	return b, err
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
	chunk   = 4 << 20
	overlap = 2 * page // longer than anything looked for
)

type block struct {
	at    uint64
	words []uint64
	fresh int // words before this one begin here; those after are the next block's too
}

// each gives visit all of the process's own memory that is there, block by
// block, on every processor. Pages never touched are left out.
func (p *process) each(deadline time.Time, visit func(block)) (uint64, error) {
	pagemap, err := os.Open(fmt.Sprintf("/proc/%d/pagemap", p.pid))
	if err != nil {
		return 0, err
	}
	defer pagemap.Close()
	work := make(chan span)
	var read atomic.Uint64
	var late atomic.Bool
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buffer := make([]uint64, (chunk+overlap)/8)
			raw := unsafe.Slice((*byte)(unsafe.Pointer(&buffer[0])), chunk+overlap)
			there := make([]byte, (chunk+overlap)/page*8)
			for s := range work {
				if time.Now().After(deadline) {
					late.Store(true)
					continue
				}
				whole := min(s.to, s.from+chunk+overlap) - s.from
				n, _ := pagemap.ReadAt(there[:whole/page*8], int64(s.from/page*8))
				pages, any := uint64(n/8), false
				present := func(i uint64) bool { return i < pages && there[i*8+7]&0xC0 != 0 }
				for i := uint64(0); i < whole/page; {
					j := i
					for j < whole/page && present(j) == present(i) {
						j++
					}
					if present(i) {
						any = true
						k, _ := p.mem.ReadAt(raw[i*page:j*page], int64(s.from+i*page))
						clear(raw[i*page+uint64(k) : j*page])
						read.Add(uint64(k))
					} else {
						clear(raw[i*page : j*page])
					}
					i = j
				}
				if any {
					visit(block{s.from, buffer[:whole/8], int(min(chunk, whole) / 8)})
				}
			}
		}()
	}
	for _, s := range p.writable {
		for at := s.from; at < s.to; at += chunk {
			work <- span{at, s.to}
		}
	}
	close(work)
	wg.Wait()
	if late.Load() {
		return read.Load(), errors.New("out of time")
	}
	return read.Load(), nil
}
