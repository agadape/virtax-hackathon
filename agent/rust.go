package main

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"slices"
	"sort"
)

// Rust's rand, from 0.7 on, takes its numbers from ChaCha. Every thread that asks
// has a generator, which takes a new key from the kernel after 64 KB. A program may
// have more, such as StdRng, which never do. Each has a key, a count of the blocks
// made with it, and the last four of those, which it gives out word by word. Where
// it has them depends on the versions of rand and of the compiler. But it proves
// itself: only from that key and that count does ChaCha make those blocks.
const (
	kindRust = "rust-rand"

	rustReady  = 4 * 64  // how many bytes it makes at a time
	rustReseed = 1 << 16 // and after how many a thread's takes a new key
	rustWords  = rustReady / 8
	rustNear   = 48 // how many words from its key the blocks may begin

	chachaMiddle = 0x79622d323320646e // of ChaCha's first words, when they begin between two of 64 bits
)

// rustState is what more there is to know of one.
type rustState struct {
	ready   uint64 // where its blocks are, or 0 before the first are made
	rounds  int
	inFirst bool // since 0.10 their first word has how many words are given out
}

// rustRounds are rand's own, and those of the generators named after theirs.
var rustRounds = []int{12, 20, 8}

// rustBlocks are those that it made last when it has this key and count.
func rustBlocks(key []byte, count uint64, rounds int) (all []byte) {
	in := []uint64{chacha0, chacha1, 0, 0, 0, 0, 0, 0}
	for i := range 4 {
		in[2+i] = binary.LittleEndian.Uint64(key[8*i:])
	}
	for i := range uint64(4) {
		in[6] = count - 4 + i
		for _, v := range chachaOf(in, rounds) {
			all = binary.LittleEndian.AppendUint64(all, v)
		}
	}
	return
}

// large is whether at most one of these words is a small number or a pointer. Of
// random ones hardly any is.
func large(w []uint64) bool {
	small := 0
	for _, v := range w {
		if v>>48 == 0 {
			small++
		}
	}
	return small <= 1
}

// isKey is whether these bytes can be a key that nothing was made with yet, so
// that nothing proves it: they are random, and no text.
func isKey(b []byte) bool {
	beyond := 0
	for _, v := range b {
		beyond += int(v >> 7)
	}
	return looksRandom(b) && beyond >= 2
}

func bytesOf(w []uint64) (b []byte) {
	for _, v := range w {
		b = binary.LittleEndian.AppendUint64(b, v)
	}
	return
}

// rustAt is the generator that this word is a part of: how many blocks one of rand
// 0.7 to 0.9 made, or what comes after that when it made none, or where ChaCha's
// own words begin, which one of 0.10 has before its key.
func (p *process) rustAt(w []uint64, i int, at uint64) (t target, ok bool) {
	v := w[i]
	one := func(key int, more rustState) (target, bool) {
		from := at - uint64(i-key)*8
		t := target{kind: kindRust, pid: p.pid, at: from, of: from, old: bytesOf(w[key : key+6]), rust: more, bytes: []span{{from, from + 32}}}
		if more.ready != 0 {
			t.bytes = append(t.bytes, span{more.ready, more.ready + rustReady})
		}
		return t, true
	}
	none := func(from int) bool {
		return from >= 0 && from+rustWords <= len(w) && !slices.ContainsFunc(w[from:from+rustWords], func(v uint64) bool { return v != 0 })
	}
	switch {
	case v == chacha0:
		return p.rustFrom(at)
	case v == chachaMiddle:
		return p.rustFrom(at - 4)
	case v == 0 || v >= 1<<32 || i+1 >= len(w):
	case v == rustReseed && w[i+1] == rustReseed || v == rustWords*2 && (none(i-6-rustWords) || none(i+1) || none(i-rustWords)):
		if i >= 6 && w[i-1]|w[i-2] == 0 && isKey(bytesOf(w[i-6:i-2])) {
			return one(i-6, rustState{rounds: rustRounds[0]})
		}
		if i+8 <= len(w) && w[i+6]|w[i+7] == 0 && isKey(bytesOf(w[i+2:i+6])) { // up to 0.8, after a word that is nothing
			return one(i+2, rustState{rounds: rustRounds[0]})
		}
	}
	if v == 0 || v >= 1<<32 || v%4 != 0 || at%16 != 0 || i < 4 || i+1 >= len(w) || w[i+1] != 0 || !large(w[i-4:i]) {
		return
	}
	key := i - 4
	near := w[max(0, key-rustNear):min(len(w), key+rustNear+rustWords)]
	for _, rounds := range rustRounds {
		in := []uint64{chacha0, chacha1, w[key], w[key+1], w[key+2], w[key+3], v - 4, 0}
		first := chachaOf(in, rounds)
		for j := range near {
			if near[j] == first[0] && len(near)-j >= rustWords && slices.Equal(near[j:j+8], first) &&
				bytes.Equal(bytesOf(near[j:j+rustWords]), rustBlocks(bytesOf(w[key:key+4]), v, rounds)) {
				return one(key, rustState{ready: at - uint64(i-max(0, key-rustNear)-j)*8, rounds: rounds})
			}
		}
	}
	return
}

// rustFrom is the generator of rand 0.10 whose ChaCha has its words from here on.
// Many other things have such words, and most are what is left of one.
func (p *process) rustFrom(at uint64) (t target, ok bool) {
	in, found := p.writable.of(at)
	if !found || at+64 > in.to {
		return
	}
	from := max(in.from, at-rustNear*8)
	b, err := p.read(from, int(min(in.to, at+64+rustNear*8+rustReady)-from))
	if err != nil {
		return
	}
	state := b[at-from:][:64]
	key, count := state[16:48], binary.LittleEndian.Uint64(state[48:])
	if binary.LittleEndian.Uint64(state) != chacha0 || binary.LittleEndian.Uint64(state[8:]) != chacha1 || binary.LittleEndian.Uint64(state[56:]) != 0 || count%4 != 0 {
		return
	}
	t = target{kind: kindRust, pid: p.pid, at: at + 16, of: at + 16, old: slices.Clone(state[16:]), bytes: []span{{at + 16, at + 48}}}
	if count == 0 { // the number of all its words, and nothing yet in the others
		unused := append([]byte{rustReady / 4}, make([]byte, rustReady-1)...)
		before := int(at-from) - rustReady
		t.rust.rounds = rustRounds[0]
		return t, isKey(key) && (before >= 0 && bytes.Equal(b[before:][:rustReady], unused) || bytes.HasPrefix(b[at-from+64:], unused))
	}
	for _, rounds := range rustRounds {
		blocks := rustBlocks(key, count, rounds)
		i := bytes.Index(b, blocks[4:]) - 4
		if i < 0 {
			continue
		}
		if given := binary.LittleEndian.Uint32(b[i:]); given >= 1 && given <= rustReady/4 || bytes.Equal(b[i:i+4], blocks[:4]) {
			t.rust = rustState{from + uint64(i), rounds, true}
			t.bytes = append(t.bytes, span{t.rust.ready, t.rust.ready + rustReady})
			return t, true
		}
	}
	return
}

// freshRust is what to write over one, and where: another key, and the blocks that
// it would have made with that. It is right at any moment but one, when a thread
// has the old key in hand, which uses tells.
func (p *process) freshRust(t target) (at uint64, b []byte, err error) {
	old, err := p.read(t.at, len(t.old))
	if err != nil || !bytes.Equal(old, t.old) {
		return 0, nil, errChanged
	}
	key, count := fresh(32), binary.LittleEndian.Uint64(old[32:])
	if t.rust.ready == 0 {
		return t.at, key, nil
	}
	at = min(t.at, t.rust.ready)
	b, err = p.read(at, int(max(t.at+32, t.rust.ready+rustReady)-at))
	if err != nil {
		return 0, nil, err
	}
	blocks, was := b[t.rust.ready-at:][:rustReady], rustBlocks(old[:32], count, t.rust.rounds)
	given := slices.Clone(blocks[:4])
	first := bytes.Equal(given, was[:4])
	if !bytes.Equal(blocks[4:], was[4:]) || !first && !t.rust.inFirst {
		return 0, nil, errChanged
	}
	copy(blocks, rustBlocks(key, count, t.rust.rounds))
	if !first {
		copy(blocks, given)
	}
	copy(b[t.at-at:], key)
	return at, b, nil
}

// reseeds is whether a thread's generator has made all that it makes with one key,
// and is in the hand of this thread, which may have the next key there too.
func (p *process) reseeds(t target, stack []uint64) bool {
	if t.kind != kindRust {
		return false
	}
	count, err := p.words(t.at+32, 1)
	if err != nil || count[0]*64 != rustReseed {
		return false
	}
	in := span{t.at, t.at + 48}
	if t.rust.ready != 0 {
		in = span{min(in.from, t.rust.ready), max(in.to, t.rust.ready+rustReady)}
	}
	in.from -= 32 // what counts who has it, and ChaCha's own words
	return slices.ContainsFunc(stack, in.has)
}

// turns is how many bits an instruction of x86-64 turns 32 to the left, by itself or
// as one of a pair, when this is the part of it that tells what it does.
func turns(b []byte) byte {
	switch more := b[1] &^ 7; {
	case b[0] == 0x72 && more == 0xF0, b[0] == 0x72 && more == 0xC8, b[0] == 0xC1 && more == 0xC0: // pslld, vprold, rol
		return b[2]
	case b[0] == 0x72 && more == 0xD0, b[0] == 0x72 && more == 0xC0, b[0] == 0xC1 && more == 0xC8: // psrld, vprord, ror
		return 32 - b[2]
	}
	return 0
}

// mixers finds the functions of a file that turn words as ChaCha does, by 12 bits
// and then by 7. A thread that is in one has the key in its registers, and what it
// makes of that nobody can change.
func mixers(whole []byte) (all []span) {
	f, err := elf.NewFile(bytes.NewReader(whole))
	if err != nil {
		return
	}
	var begin []uint64 // where the functions do, in order, as the file says for whoever goes up a stack
	for _, p := range f.Progs {
		if p.Type != elf.PT_GNU_EH_FRAME || p.Off+p.Filesz > uint64(len(whole)) || p.Filesz < 12 {
			continue
		}
		h := whole[p.Off : p.Off+p.Filesz]
		if h[0] != 1 || h[2] != 3 || h[3] != 0x3B { // of the only kind that linkers write
			continue
		}
		for h = h[12:]; len(h) >= 8; h = h[8:] {
			begin = append(begin, p.Vaddr+uint64(int64(int32(binary.LittleEndian.Uint32(h)))))
		}
	}
	const reach = 512
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Flags&elf.PF_X == 0 || p.Off+p.Filesz > uint64(len(whole)) {
			continue
		}
		code, twelve := whole[p.Off:p.Off+p.Filesz], -reach
		for i := 0; i+3 <= len(code); i++ {
			if code[i] != 0x72 && code[i] != 0xC1 {
				continue
			}
			by := turns(code[i:])
			if by == 12 {
				twelve = i
			}
			if by != 7 || i-twelve >= reach {
				continue
			}
			at := p.Vaddr + uint64(i)
			in := span{at - min(at, 4*reach), at + 4*reach}
			if n := sort.Search(len(begin), func(n int) bool { return begin[n] > at }); n > 0 {
				in.from = max(in.from, begin[n-1])
				if n < len(begin) {
					in.to = min(in.to, begin[n])
				}
			}
			if last := len(all) - 1; last >= 0 && in.from <= all[last].to {
				all[last].to = max(all[last].to, in.to)
			} else {
				all = append(all, in)
			}
		}
	}
	return
}
