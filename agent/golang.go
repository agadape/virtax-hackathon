package main

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"os"
	"regexp"
	"slices"
)

// Since Go 1.22 the functions of math/rand and math/rand/v2 take their numbers from
// the runtime, which has a generator for each thread, and one more that seeds those
// of new threads. rand.NewChaCha8 makes another of the same kind. Each has 32 numbers
// ready, then its seed, how many of the numbers are given out and how many there are,
// and which blocks of ChaCha8 they are. So it proves itself: only from that seed and
// that count does ChaCha8 make those numbers.
const (
	kindGo       = "go-rand"
	kindGoSource = "go-source"
	kindGoLeft   = "go-left"

	goReady = 32 * 8        // how many bytes it makes at a time
	goWords = goReady/8 + 4 // how many words from its first to how many are given out
	goLast  = 12            // the count of the last blocks that it makes with one seed
	goNext  = goReady/8 - 4 // where among those the next seed is

	goApart = 334 // how far apart the two places in the table of a rand.NewSource are
)

var goVersion = regexp.MustCompile(`(?s)^.go1\.(\d+)`)

// The versions whose generator the agent knows, each tried.
var knownGo = []string{"22", "23", "24", "25", "26", "27", "28"}

// goMore are functions that make, or keep, random numbers in a way that proves
// nothing. A program has their names if it calls them, also without its symbols.
var goMore = []struct{ function, what string }{
	{"math/rand/v2.NewPCG", "a generator that it made with rand.NewPCG"},
	{"math/rand/v2.(*PCG).Uint64", "a generator that it made with rand.NewPCG"},
	{"golang.org/x/exp/rand.NewSource", "golang.org/x/exp/rand"},
	{"github.com/valyala/fastrand.Uint32", "github.com/valyala/fastrand"},
	{"github.com/google/uuid.EnableRandPool", "the pool of github.com/google/uuid"},
	{"github.com/jaevor/go-nanoid.Standard", "github.com/jaevor/go-nanoid"},
	{"lukechampine.com/frand.New", "lukechampine.com/frand"},
}

// goMakes is a part of the function that makes the blocks, which is written in
// assembly and the same in every version: it puts the counts of four blocks side by
// side. goMade is how that function ends, and goBetween what is between functions.
var (
	goMakes   = []byte{0x89, 0x0C, 0x24, 0xFF, 0xC1, 0x89, 0x4C, 0x24, 0x04, 0xFF, 0xC1, 0x89, 0x4C, 0x24, 0x08, 0xFF, 0xC1, 0x89, 0x4C, 0x24, 0x0C}
	goMade    = []byte{0x66, 0x4C, 0x0F, 0x6E, 0xF8}
	goBetween = byte(0xCC)
)

// golangIn tells of the Go that a file was made with, if one was, and where in the
// file the function is that makes the blocks.
func golangIn(whole []byte) (makers []maker, makes span) {
	if !bytes.Contains(whole, goText) {
		return
	}
	minor := ""
	for b := whole; minor == ""; { // a program that reads such files has the text too
		i := bytes.Index(b, goText)
		if i < 0 {
			break
		}
		if m := goVersion.FindSubmatch(b[min(i+32, len(b)):min(i+64, len(b))]); m != nil {
			minor = string(m[1])
		}
		b = b[i+len(goText):]
	}
	has := func(name string) bool { return bytes.Contains(whole, append([]byte(name), 0)) }
	if has("crypto/internal/boring._Cfunc__goboringcrypto_RAND_bytes") {
		makers = append(makers, maker{"Go's BoringCrypto", secret})
	}
	at := bytes.Index(whole, goMakes)
	// Without the names nothing would tell of a generator of the program's own.
	if !slices.Contains(knownGo, minor) || at < 0 || !has("runtime.mrandinit") {
		return append(makers, maker{"Go's math/rand", playful}), span{}
	}
	makers = append(makers, maker{"Go 1." + minor, repaired}) // its crypto/rand asks the kernel each time
	for _, more := range goMore {
		if m := (maker{more.what, playful}); has(more.function) && !slices.Contains(makers, m) {
			makers = append(makers, m)
		}
	}
	from, to := max(at-128, 0), min(at+page, len(whole))
	from += bytes.LastIndexByte(whole[from:at], goBetween) + 1
	if end := bytes.Index(whole[at:to], goMade); end >= 0 {
		to = at + end + len(goMade) + 8
	}
	return makers, span{uint64(from), uint64(to)}
}

// goBlocks are the four blocks that Go makes of a seed at a time. They lie side by
// side, a word of each in turn, and only the words of the seed are added in the end.
func goBlocks(seed []byte, count uint32) []byte {
	in := []uint64{chacha0, chacha1, 0, 0, 0, 0, 0, 0}
	for i := range 4 {
		in[2+i] = binary.LittleEndian.Uint64(seed[8*i:])
	}
	all := make([]byte, goReady)
	for i := range uint32(4) {
		in[6] = uint64(count + i)
		begin, made := bytesOf(in), bytesOf(chachaOf(in, 8))
		for j := range 16 {
			v := binary.LittleEndian.Uint32(made[4*j:])
			if j < 4 || j >= 12 {
				v -= binary.LittleEndian.Uint32(begin[4*j:])
			}
			binary.LittleEndian.PutUint32(all[16*j+4*int(i):], v)
		}
	}
	return all
}

// golangAt is the generator that has in this word how many numbers it gave out, or
// whether one there was making its next numbers. It counts on before it makes them,
// and after the last of a seed it first takes the next seed from them.
func (p *process) golangAt(w []uint64, i int, at uint64) (t target, ok, making bool) {
	if i < goWords || i+1 >= len(w) {
		return
	}
	given, ready, count := uint32(w[i]), w[i]>>32, uint32(w[i+1])
	if ready != goReady/8 && ready != goNext || given > goReady/8 || count > goLast+4 || count%4 != 0 || !large(w[i-4:i]) {
		return
	}
	numbers, seed := bytesOf(w[i-goWords:i-4]), bytesOf(w[i-4:i])
	made := func(count uint32) bool { return bytes.Equal(numbers, goBlocks(seed, count)) }
	if count <= goLast && made(count) {
		from := at - goWords*8
		return target{kind: kindGo, pid: p.pid, at: from, of: from, old: append(seed, byte(count)), bytes: []span{{from, from + goWords*8}}}, true, false
	}
	next := bytes.Equal(seed[:8], numbers[goNext*8:][:8]) // of the next seed one word or more is there
	return t, false, uint64(given) >= ready && (count > 0 && made(count-4) || next && count%(goLast+4) == 0)
}

// freshGo is another seed for one, and the numbers that it would have made with it.
// They are right at any moment when no thread is making the next.
func (p *process) freshGo(t target) ([]byte, error) {
	w, err := p.words(t.at, goWords+2)
	if err != nil {
		return nil, err
	}
	now, ok, _ := p.golangAt(w, goWords, t.at+goWords*8)
	if !ok || !bytes.Equal(now.old, t.old) {
		return nil, errChanged
	}
	seed := fresh(32)
	return append(goBlocks(seed, uint32(t.old[32])), seed...), nil
}

// goTable is that of a rand.NewSource, of which math/rand has one too after rand.Seed.
// Each number is the sum of two in it, and takes the place of one of them.
var goTable = twister{n: 607, bits: 64, room: 8}

// goSourceAt is the one that has in this word the second of its two places in the
// table, or whether one there was between moving the first and the second.
func (p *process) goSourceAt(w []uint64, i int, at uint64) (t target, ok, making bool) {
	first, second, n := int64(w[i-1]), int64(w[i]), int64(goTable.n)
	if first < -1 || first >= n || second < -1 || second >= n || i+goTable.n >= len(w) {
		return
	}
	if v := int64(w[i+1]); -1 <= v && v < n {
		return // this is what is before one, and its first place
	}
	off := (second - first - goApart + 2*n) % n
	if off > 1 || !p.isTable(goTable, w[i+1:]) {
		return
	}
	from := at + 8
	t = target{kind: kindGoSource, pid: p.pid, at: from, of: from, old: bytesOf(w[i-1 : i+1+goTable.n]), bytes: []span{{from, from + uint64(goTable.length())*8}}}
	making = off == 1 || first < 0 || second < 0 // each goes down by one, and from 0 to the end
	return t, !making, making
}

// whole is where all of one is, from its first place to the end of its table.
func (t target) whole() span { return span{t.at - 16, t.at - 16 + uint64(len(t.old))} }

// goLeftAt is what Read of math/rand has left of a number, when this word says how many
// bytes of it that are. Before that come the number, and twice what makes them: its type
// for one interface or another, and where it is. Many a Go program has the same thing
// there for two interfaces, but only math/rand has a Source and then a Source64.
func (p *process) goLeftAt(w []uint64, i int, at uint64) (t target, ok bool) {
	if i < 5 || w[i] == 0 || w[i] > 6 || w[i-1] == 0 || bits.Len64(w[i-1]) > goLeft(w[i]) || w[i-4] == 0 || w[i-4] != w[i-2] {
		return
	}
	source := p.goSourceType(w[i-5], 2)
	if source == 0 || p.goSourceType(w[i-3], 3) != source {
		return
	}
	from := at - 8
	return target{kind: kindGoLeft, pid: p.pid, at: from, of: from, old: bytesOf(w[i-5 : i+1])}, true
}

// goSourceType is what type this table has for an interface of math/rand's with so many
// functions, or 0 if it is no such table.
func (p *process) goSourceType(table, functions uint64) uint64 {
	if table == 0 || table%8 != 0 {
		return 0
	}
	is, err := p.words(table, 4)
	if err != nil || !p.code.has(is[3]) || is[0]%8 != 0 {
		return 0
	}
	face, err := p.words(is[0], 9)
	if err != nil || face[8] != functions {
		return 0
	}
	if of, err := p.read(face[6], len(goRand)); err != nil || string(of) != goRand {
		return 0
	}
	return is[1]
}

// goRand is how Go writes the name of a package.
const goRand = "\x00\x09math/rand"

// goLeft is how many bits are left of a number of 63 with so many whole bytes.
func goLeft(count uint64) int { return int(8*count + 7) }

// freshGoLeft is as much that is new.
func (p *process) freshGoLeft(t target) ([]byte, error) {
	if now, err := p.read(t.at-32, len(t.old)); err != nil || !bytes.Equal(now, t.old) {
		return nil, errChanged
	}
	left := goLeft(binary.LittleEndian.Uint64(t.old[40:]))
	return bytesOf([]uint64{binary.LittleEndian.Uint64(fresh(8))>>(64-left) | 1}), nil
}

// golangLacks is whether fewer generators were found than there must be. The runtime
// has one, and every thread that it began. Where C is in it too others begin some.
func (p *process) golangLacks(found int) bool {
	if len(p.golang) == 0 {
		return false
	}
	least := 1
	if threads, err := os.ReadDir(p.file("task")); err == nil && len(p.code) == 1 && p.static {
		least += len(threads)
	}
	return found < least
}
