package main

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"math/bits"
	"regexp"
	"slices"
)

// Programs and libraries in C that make random values from memory of their own.
// None of them looks whether it was copied.

const (
	kindRedis    = "redis"
	kindNginx    = "nginx-request-id"
	kindPostgres = "postgres-random"
	kindMySQL    = "mysql-rand"
	kindSQLite   = "sqlite"
	kindPHP      = "php-lcg"
)

// keeper is a function that keeps random state in variables of its file. What
// refers to them is in its code, so that no build needs to be known.
type keeper struct {
	kind  string
	file  *regexp.Regexp
	named string // a function that others may call, which a stripped program has too: this one, or one that only comes with it
	state uint64 // how many bytes the state has
	made  uint64 // and how many the number near it that is 0 until it is made, if there is one
}

var keepers = []keeper{
	// Passwords (ACL GENPASS), run ids and what a cluster signs: HMAC of a counter with a seed.
	{kindRedis, regexp.MustCompile(`/(redis|valkey)-[\w-]+$`), "getRandomBytes", 64, 4},
	// $request_id since 1.31: SipHash of a counter with a key.
	{kindNginx, regexp.MustCompile(`/nginx(-debug)?$`), "ngx_siphash", 16, 8},
	// random() since 15. What makes UUIDs and pgcrypto's bytes is OpenSSL.
	{kindPostgres, regexp.MustCompile(`/postgres$`), "drandom", 16, 0},
	// lcg_value(), and uniqid() with more entropy.
	{kindPHP, regexp.MustCompile(`/(lib)?php[\d.]*(-fpm|-cgi|\.so)?$`), "php_combined_lcg", 8, 0},
}

// phpTable is the variable in which PHP since 8.2 has this.
const phpTable = "random_globals"

// keeping is where a process has one.
type keeping struct {
	keeper
	code      span // the function
	variables span // its file's
	table     span // PHP's variable for it, where it has one
}

// part is a part of a file that is code: where it begins there, how long it is,
// and how much further than there the file wants it to be.
type part struct{ from, size, more uint64 }

// tables are variables that tell a debugger where Java has everything, and one of PHP's.
var tables = []string{"gHotSpotVMStructs", "gHotSpotVMTypes", phpTable}

// exported finds in a file the functions of these names that others may call, tables,
// where its variables are and which of them begin as 0, all as the file counts
// addresses, and where its code is, of which there may be several parts. And it
// answers whether the file needs no other.
func exported(whole []byte, names ...string) (functions map[string]span, variables, zeros span, code []part, static bool) {
	functions = map[string]span{}
	f, err := elf.NewFile(bytes.NewReader(whole))
	if err != nil {
		return
	}
	static = true
	for _, p := range f.Progs {
		switch {
		case p.Type == elf.PT_INTERP:
			static = false
		case p.Type != elf.PT_LOAD:
		case p.Flags&elf.PF_X != 0:
			code = append(code, part{p.Off, p.Filesz, p.Vaddr - p.Off})
		case p.Flags&elf.PF_W != 0:
			variables = span{p.Vaddr, p.Vaddr + p.Memsz}
			zeros = span{p.Vaddr + p.Filesz, p.Vaddr + p.Memsz}
		}
	}
	symbols, _ := f.DynamicSymbols()
	for _, s := range symbols {
		if slices.Contains(names, s.Name) && slices.ContainsFunc(code, func(c part) bool {
			return span{c.from, c.from + c.size}.has(s.Value - c.more)
		}) || slices.Contains(tables, s.Name) {
			functions[s.Name] = span{s.Value, s.Value + s.Size}
		}
	}
	return
}

// moved is how much further than the file wants it everything is, when what is
// at this offset in it is at this address. Two parts may share a page of the
// file: a mapping that begins with it is of the later one.
func (l library) moved(offset, at uint64) uint64 {
	more := uint64(0)
	for _, c := range l.code {
		if c.from&^(page-1) <= offset && offset < c.from+c.size {
			more = c.more
		}
	}
	return at - offset - more
}

// refers answers which variables this code may refer to. An instruction of
// x86-64 has the distance to one from its own end, which is up to four bytes
// further. A few answers are chance.
func refers(code []byte, at uint64, variables span) (all []uint64) {
	for i := 0; i+4 <= len(code); i++ {
		distance := uint64(int64(int32(binary.LittleEndian.Uint32(code[i:]))))
		for _, more := range []uint64{4, 5, 8} {
			if to := at + uint64(i) + more + distance; variables.has(to) && !slices.Contains(all, to) {
				all = append(all, to)
			}
		}
	}
	return
}

// looksRandom is whether so few bytes can be: random ones are hardly ever 0, and
// hardly ever the same, as those of pointers, numbers and texts often are.
func looksRandom(b []byte) bool {
	var times [256]int
	different := 0
	for _, v := range b {
		if times[v]++; times[v] == 1 {
			different++
		}
	}
	return times[0] <= 2+len(b)/16 && different >= len(b)*5/8
}

// kept finds the state a function keeps. It has none when that is not made yet.
func (p *process) kept(k keeping) (found *target, sure bool) {
	if k.kind == kindNginx {
		if k.code = p.nginxVariable(k.variables, "request_id"); k.code == (span{}) {
			return nil, false
		}
	}
	code, err := p.read(k.code.from, int(k.code.to-k.code.from))
	if err != nil {
		return nil, false
	}
	variables := refers(code, k.code.from, k.variables)
	if k.kind == kindPHP {
		return p.keptPHP(k, variables)
	}
	for _, at := range variables {
		state, err := p.read(at, int(k.state))
		if err != nil || at%8 != 0 {
			continue
		}
		made, unmade := k.made == 0, k.made == 0
		for _, near := range variables {
			if k.made == 0 || near%k.made != 0 || near+256 < at || near > at+256 || at <= near && near < at+k.state {
				continue
			}
			number := make([]byte, 8)
			p.mem.ReadAt(number[:k.made], int64(near))
			switch n := binary.LittleEndian.Uint64(number); {
			case n == 0:
				unmade = true
			case n < 1<<48:
				made = true
			}
		}
		switch {
		case made && looksRandom(state):
			if found != nil && at < found.at+k.state && found.at < at+k.state { // a part of the same
				at = min(at, found.at)
			} else if found != nil {
				return nil, false
			}
			was, _ := p.words(at, int(k.state/8))
			found, sure = &target{kind: k.kind, pid: p.pid, at: at, of: at, was: was, code: k.code, bytes: []span{{at, at + k.state}}}, true
		case unmade && !slices.ContainsFunc(state, func(b byte) bool { return b != 0 }):
			sure = true
		}
	}
	return
}

// PHP's lcg_value() has two numbers, each below a prime of its own, and nothing that would
// prove them. But PHP says itself where they are, and whether it has made them: until 8.1
// in three numbers side by side that the function refers to, then behind two pointers, and
// since 8.4 in its variable. Since 8.2 each request begins without.
const (
	phpFirst  = 2147483563
	phpSecond = 2147483399
)

func isPHP(w uint64) bool {
	first, second := uint32(w), uint32(w>>32)
	return first > 0 && first < phpFirst && second > 0 && second < phpSecond
}

func (p *process) keptPHP(k keeping, variables []uint64) (found *target, sure bool) {
	at, seeded := uint64(0), uint64(0)
	switch long := k.table.to - k.table.from; {
	case long == 32:
		seeded = k.table.from + 8
		status, err := p.words(k.table.from, 1)
		if err != nil || !p.writable.has(status[0]) {
			return nil, false
		}
		state, err := p.words(status[0], 2)
		if err != nil || !p.writable.has(state[1]) {
			return nil, false
		}
		at = state[1]
	case long > 2500 && long < 2600:
		seeded, at = k.table.from, k.table.from+24
	case long > 4: // until 8.1 a file of the kernel's has this name, a number of four bytes
		return nil, false
	default:
		slices.Sort(variables) // what is there only by chance comes behind the three, in the same place
		for _, v := range variables {
			if v%4 == 0 && slices.Contains(variables, v+4) && slices.Contains(variables, v+8) {
				if at != 0 && v > at+8 {
					return nil, false
				} else if at == 0 {
					at, seeded = v, v+8
				}
			}
		}
		if at == 0 {
			return nil, false
		}
	}
	made, err := p.read(seeded, 1)
	if err != nil || made[0] > 1 {
		return nil, false
	}
	if made[0] == 0 {
		return nil, true
	}
	was, err := p.words(at, 1)
	if err != nil || !isPHP(was[0]) {
		return nil, false
	}
	return &target{kind: kindPHP, pid: p.pid, at: at, of: at, was: was, code: k.code, bytes: []span{{at, at + 8}}}, true
}

// nginxVariable is the code of the function that makes one of nginx's variables,
// by the table that has their names. How long it is the table does not say.
func (p *process) nginxVariable(variables span, name string) span {
	w, _ := p.words(variables.from&^7, int(variables.to-variables.from)/8)
	for i := 0; i+3 < len(w); i++ { // the name's length and text, what sets it, what gets it
		if w[i] == uint64(len(name)) && w[i+1] != 0 && p.code.has(w[i+3]) {
			if text, err := p.read(w[i+1], len(name)); err == nil && string(text) == name {
				return span{w[i+3], w[i+3] + 400}
			}
		}
	}
	return span{}
}

// MySQL and MariaDB: RAND(), of each connection and one for all that seeds them,
// from which MariaDB takes the challenge of a login too. It is struct
// rand_struct: two seeds, and what they stay below, as an integer and as a double.
const (
	mostMySQL       = 0x3FFFFFFF
	mostMySQLDouble = 0x41CFFFFFFF800000
)

func isMySQL(w []uint64) bool {
	return len(w) > 3 && w[2] == mostMySQL && w[3] == mostMySQLDouble && w[0] < mostMySQL && w[1] < mostMySQL && w[0]|w[1] != 0
}

// SQLite since 3.40: randomblob(), random() and the names of its files come from
// ChaCha20. A struct has what it was given, and next to it what it gave for that,
// of which some is left. It proves itself: only the same function gives the same.
const (
	chacha0 = 0x3320646e61707865 // "expand 32-byte k"
	chacha1 = 0x6b20657479622d32
)

func isSQLite(w []uint64) bool {
	return len(w) > 16 && w[0] == chacha0 && w[1] == chacha1 && byte(w[16]) <= 64 && slices.Equal(chacha(w[:8]), w[8:16])
}

// makesSQLite is whether SQLite was stopped after it counted on and before it had
// written all it gives for that: then the rest is still from the count before.
func makesSQLite(w []uint64) bool {
	if len(w) <= 16 || w[0] != chacha0 || w[1] != chacha1 || w[2]|w[3]|w[4]|w[5] == 0 || byte(w[16]) > 64 {
		return false
	}
	in := slices.Clone(w[:8])
	now := chacha(in)
	in[6] = in[6]>>32<<32 | uint64(uint32(in[6])-1)
	before, first := chacha(in), make([]uint64, 8)
	mixed := func(old []uint64) bool {
		for i := range 16 {
			if v, half := uint32(w[8+i/2]>>(i%2*32)), i%2*32; v != uint32(now[i/2]>>half) && v != uint32(old[i/2]>>half) {
				return false
			}
		}
		return true
	}
	return mixed(before) || mixed(first)
}

// chacha is ChaCha20's block for this input.
func chacha(in []uint64) []uint64 { return chachaOf(in, 20) }

func chachaOf(in []uint64, rounds int) []uint64 {
	var x [16]uint32
	for i := range x {
		x[i] = uint32(in[i/2] >> (i % 2 * 32))
	}
	start := x
	quarter := func(a, b, c, d int) {
		x[a] += x[b]
		x[d] = bits.RotateLeft32(x[d]^x[a], 16)
		x[c] += x[d]
		x[b] = bits.RotateLeft32(x[b]^x[c], 12)
		x[a] += x[b]
		x[d] = bits.RotateLeft32(x[d]^x[a], 8)
		x[c] += x[d]
		x[b] = bits.RotateLeft32(x[b]^x[c], 7)
	}
	for range rounds / 2 {
		for i := range 4 {
			quarter(i, 4+i, 8+i, 12+i)
		}
		for i := range 4 {
			quarter(i, 4+(i+1)%4, 8+(i+2)%4, 12+(i+3)%4)
		}
	}
	out := make([]uint64, 8)
	for i := range x {
		out[i/2] |= uint64(x[i]+start[i]) << (i % 2 * 32)
	}
	return out
}

// freshPrograms is what to write over a state of these kinds, and where. It is
// right at any moment: what a function has in hand is then half old and half new.
func (p *process) freshPrograms(t target) (at uint64, b []byte, err error) {
	n := 17
	if t.kind == kindPHP { // it may be the last in its memory
		n = 1
	}
	w, err := p.words(t.at, max(len(t.was), n))
	if err != nil {
		return 0, nil, err
	}
	switch t.kind {
	case kindMySQL:
		if !isMySQL(w) {
			return 0, nil, errChanged
		}
		seeds := fresh(8)
		for i := range 2 {
			b = binary.LittleEndian.AppendUint64(b, 1+uint64(binary.LittleEndian.Uint32(seeds[4*i:]))%(mostMySQL-1))
		}
	case kindSQLite:
		if !isSQLite(w) {
			return 0, nil, errChanged
		}
		counter := w[6] << 32 >> 32
		for i, v := range fresh(48) {
			w[2+i/8] = w[2+i/8]&^(0xFF<<(i%8*8)) | uint64(v)<<(i%8*8)
		}
		w[6] = w[6]>>32<<32 | counter
		for _, v := range append(w[:8:8], chacha(w[:8])...) {
			b = binary.LittleEndian.AppendUint64(b, v)
		}
	case kindPHP:
		if w[0] != t.was[0] {
			return 0, nil, errChanged
		}
		seeds := fresh(16)
		first, second := 1+binary.LittleEndian.Uint64(seeds)%(phpFirst-1), 1+binary.LittleEndian.Uint64(seeds[8:])%(phpSecond-1)
		b = binary.LittleEndian.AppendUint64(nil, first|second<<32)
	default:
		if !slices.Equal(w[:len(t.was)], t.was) {
			return 0, nil, errChanged
		}
		b = fresh(len(t.was) * 8)
	}
	return t.at, b, nil
}

// empty is whether the list of its generators that GnuTLS has since 3.8, one for
// each thread that ever asked, is there and has none. It is Gnulib's linked list
// with a table: how to use it, its functions, the table, the first and the last
// one, which are the list's own when there are none, and how many there are.
func (p *process) empty(variables, code span) (found bool) {
	w, _ := p.words(variables.from&^7, int(variables.to-variables.from)/8)
	for _, list := range w {
		if list%8 != 0 || !p.writable.has(list) || variables.has(list) {
			continue
		}
		l, err := p.words(list, 13)
		if err != nil || !variables.has(l[0]) || !code.has(l[3]) || l[4]&0xff > 1 || l[9] == 0 || l[10] == 0 {
			continue
		}
		if own := list + 7*8; l[9] != own || l[10] != own || l[12] != 0 {
			return false
		}
		found = true
	}
	return
}
