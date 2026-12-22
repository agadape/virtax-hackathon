package main

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

type span struct{ from, to uint64 }

type process struct {
	mem        *os.File
	rw, exec   []span
	inside     uint32 // the pid the program itself sees
}

func open(pid int) (*process, error) {
	mem, err := os.OpenFile(fmt.Sprintf("/proc/%d/mem", pid), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	p := &process{mem: mem}
	maps, _ := os.ReadFile(fmt.Sprintf("/proc/%d/maps", pid))
	for _, line := range strings.Split(string(maps), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		a, b, _ := strings.Cut(f[0], "-")
		from, _ := strconv.ParseUint(a, 16, 64)
		to, _ := strconv.ParseUint(b, 16, 64)
		if strings.HasPrefix(f[1], "rw-p") {
			p.rw = append(p.rw, span{from, to})
		} else if f[1][2] == 'x' {
			p.exec = append(p.exec, span{from, to})
		}
	}
	status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for _, line := range strings.Split(string(status), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "NSpid:" {
			n, _ := strconv.Atoi(f[len(f)-1])
			p.inside = uint32(n)
		}
	}
	return p, nil
}

func in(spans []span, a uint64) bool {
	for _, s := range spans {
		if a >= s.from && a < s.to {
			return true
		}
	}
	return false
}

func (p *process) name(typ uint64) string {
	var b [8]byte
	if _, err := p.mem.ReadAt(b[:], int64(typ+24)); err != nil {
		return ""
	}
	s := make([]byte, 24)
	n, _ := p.mem.ReadAt(s, int64(binary.LittleEndian.Uint64(b[:])))
	before, _, _ := strings.Cut(string(s[:n]), "\x00")
	return before
}

func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

// V8's generator: numbers/math-random.cc and base/utils/random-number-generator.h.
func step(s0, s1 uint64) (uint64, uint64) {
	a, b := s0, s1
	a ^= a << 23
	a ^= a >> 17
	a ^= b
	a ^= b >> 26
	return b, a
}

func stepBack(s0, s1 uint64) uint64 {
	t := s1 ^ s0 ^ s0>>26
	x := t
	for i := 0; i < 4; i++ {
		x = t ^ x>>17
	}
	o := x
	for i := 0; i < 3; i++ {
		o = x ^ o<<23
	}
	return o
}

func mantissa(w uint64) (uint64, bool) {
	f := math.Float64frombits(w)
	if !(f >= 0 && f < 1) {
		return 0, false
	}
	return math.Float64bits(f+1) & (1<<52 - 1), true
}

type cache struct{ at, last, before uint64 }

func mend(pid int) {
	start := time.Now()
	p, err := open(pid)
	if err != nil {
		logf("pid %d: %v", pid, err)
		return
	}
	defer p.mem.Close()
	var bytesRead int
	var drbgs, uuids, twisters, states int
	var caches []cache
	var patched []uint64
	type pair struct{ at, s0, s1 uint64 }
	write := func(at uint64, b []byte) bool {
		_, err := p.mem.WriteAt(b, int64(at))
		if err != nil {
			logf("write %x: %v", at, err)
		}
		return err == nil
	}
	each := func(visit func(base uint64, w []uint64)) {
		for _, s := range p.rw {
			if s.to-s.from > 1<<30 {
				continue
			}
			raw := make([]uint64, (s.to-s.from)/8)
			if len(raw) == 0 {
				continue
			}
			b := unsafe.Slice((*byte)(unsafe.Pointer(&raw[0])), len(raw)*8)
			n, _ := p.mem.ReadAt(b, int64(s.from))
			bytesRead += n
			visit(s.from, raw[:n/8])
		}
	}
	each(func(base uint64, w []uint64) {
		for i := range w {
			at := base + uint64(i)*8
			// OpenSSL 3: struct prov_drbg_st. A fork_id that is not getpid() makes it reseed itself.
			if w[i] == 1<<16 && i >= 16 && i+14 < len(w) {
				d := w[i-16:]
				strength, state := uint32(d[15]), uint32(d[29])
				if uint32(d[14]) == p.inside && (strength == 128 || strength == 192 || strength == 256) && state <= 2 &&
					d[24] > 1600000000 && d[24] < 1<<33 && d[25] > 0 && d[25] <= 1<<20 &&
					in(p.exec, d[2]) && in(p.exec, d[3]) && in(p.exec, d[4]) && in(p.exec, d[5]) {
					logf("  drbg %x strength=%d state=%d generated=%d interval=%d reseeds=%d next=%d parent=%x", at-128, strength, state, uint32(d[23]), d[23]>>32, uint32(d[26]), d[26]>>32, d[6])
					if write(at-128+112, []byte{0, 0, 0, 0}) {
						drbgs++
						patched = append(patched, at-128)
					}
				}
			}
			// Node: secureBuffer(16 * 128), the store of ready-made UUID bytes.
			if w[i] == 2048 && i >= 1 && i+6 < len(w) && w[i+1] == 2048 && w[i+2] == 2048 {
				ptr := w[i-1]
				if (w[i+4] == ptr || w[i+5] == ptr) && in(p.rw, ptr) && (in(p.exec, w[i+4]) || in(p.exec, w[i+3])) {
					if write(ptr, random(2048)) {
						uuids++
					}
				}
			}
			// V8: FixedDoubleArray(64), the store of ready-made Math.random() values.
			if w[i] == 64<<32 && i+64 < len(w) {
				ok, seen := true, map[uint64]bool{}
				for k := 1; k <= 64 && ok; k++ {
					var m uint64
					m, ok = mantissa(w[i+k])
					seen[m] = true
				}
				if ok && len(seen) > 60 {
					last, _ := mantissa(w[i+64])
					before, _ := mantissa(w[i+63])
					caches = append(caches, cache{at + 8, last, before})
				}
			}
			// CPython: random.Random, a Mersenne Twister.
			if i >= 2 && i+313 < len(w) {
				index := uint32(w[i])
				if index >= 1 && index <= 624 && w[i-2] > 0 && w[i-2] < 1<<32 && in(p.rw, w[i-1]) {
					switch p.name(w[i-1]) {
					case "Random", "random.Random", "_random.Random":
						seen := map[uint64]bool{}
						for k := 1; k < 312; k++ {
							seen[w[i+k]] = true
						}
						if len(seen) > 300 {
							b := append([]byte{0x70, 2, 0, 0}, random(624*4)...)
							if write(at, b) {
								twisters++
							}
						}
					}
				}
			}
		}
	})
	if len(caches) > 0 {
		var found []pair
		var owner []cache
		each(func(base uint64, w []uint64) {
			for i := 0; i+1 < len(w); i++ {
				for _, c := range caches {
					if w[i]>>12 == c.last && stepBack(w[i], w[i+1])>>12 == c.before {
						found = append(found, pair{base + uint64(i)*8, w[i], w[i+1]})
						owner = append(owner, c)
					}
				}
			}
		})
		for k, f := range found {
			fresh := random(16)
			s0, s1 := binary.LittleEndian.Uint64(fresh), binary.LittleEndian.Uint64(fresh[8:])
			ready := make([]byte, 0, 512)
			for i := 0; i < 64; i++ {
				s0, s1 = step(s0, s1)
				ready = binary.LittleEndian.AppendUint64(ready, math.Float64bits(math.Float64frombits(s0>>12|0x3FF0000000000000)-1))
			}
			state := binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, s0), s1)
			if write(owner[k].at, ready) && write(f.at, state) {
				states++
			}
		}
	}
	logf("mended pid %d (inside %d): openssl=%d node-uuid=%d v8-random=%d/%d python-random=%d read %d MiB in %v",
		pid, p.inside, drbgs, uuids, states, len(caches), twisters, bytesRead>>20, time.Since(start))
	go func() { // did the program notice?
		q, err := open(pid)
		if err != nil {
			return
		}
		defer q.mem.Close()
		time.Sleep(time.Second)
		for _, at := range patched {
			var b [240]byte
			q.mem.ReadAt(b[:], int64(at))
			le := binary.LittleEndian
			logf("  one second later drbg %x fork_id=%d generated=%d reseeds=%d next=%d state=%d", at, le.Uint32(b[112:]), le.Uint32(b[184:]), le.Uint32(b[208:]), le.Uint32(b[212:]), le.Uint32(b[232:]))
		}
	}()
}
