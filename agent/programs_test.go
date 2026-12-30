package main

import (
	"encoding/binary"
	"encoding/hex"
	"slices"
	"testing"
)

// Of RFC 8439, 2.3.2.
func TestChaCha(t *testing.T) {
	in, out := make([]byte, 0, 64), make([]byte, 0, 64)
	in = binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(in, chacha0), chacha1)
	rest, _ := hex.DecodeString("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f01000000000000090000004a00000000")
	in = append(in, rest...)
	var w []uint64
	for i := range 8 {
		w = append(w, binary.LittleEndian.Uint64(in[8*i:]))
	}
	for _, v := range chacha(w) {
		out = binary.LittleEndian.AppendUint64(out, v)
	}
	if got := hex.EncodeToString(out[:16]); got != "10f1e7e4d13b5915500fdd1fa32071c4" {
		t.Error(got)
	}
	if got := hex.EncodeToString(out[48:]); got != "b5129cd1de164eb9cbd083e8a2503c4e" {
		t.Error(got)
	}
}

func TestSQLite(t *testing.T) {
	p, put := memory(t)
	const at = 1<<20 + 512
	in := []uint64{chacha0, chacha1, 1, 2, 3, 4, 77, 6}
	put(at, append(append(slices.Clone(in), chacha(in)...), 13)...)
	here := target{kind: kindSQLite, at: at}
	if err := p.repair(here); err != nil {
		t.Fatal(err)
	}
	w, _ := p.words(at, 17)
	if !isSQLite(w) || uint32(w[6]) != 77 || w[16] != 13 {
		t.Errorf("it is not as SQLite would leave it: %x", w)
	}
	for i, v := range w[2:8] {
		if v == in[2+i] {
			t.Error("a part was left as it was: ", i)
		}
	}
	put(at+64, 0)
	if err := p.repair(here); err != errChanged {
		t.Error("wrote what it cannot prove: ", err)
	}
}

func TestMakesSQLite(t *testing.T) {
	state := func(counter uint64) []uint64 {
		return []uint64{chacha0, chacha1, 11, 12, 13, 14, 15<<32 | counter, 16}
	}
	is := func(s, out []uint64) bool { return makesSQLite(append(append(slices.Clone(s), out...), 64)) }
	if !is(state(7), chacha(state(6))) {
		t.Error("it had only counted on, and that was not seen")
	}
	part := append(chacha(state(7))[:3:3], chacha(state(6))[3:]...)
	part[3] = part[3]>>32<<32 | chacha(state(7))[3]<<32>>32
	if !is(state(7), part) {
		t.Error("it had written a part, and that was not seen")
	}
	if !is(state(1), make([]uint64, 8)) {
		t.Error("it had never written any, and that was not seen")
	}
	if is(state(9), chacha(state(6))) || is([]uint64{chacha0, chacha1, 0, 0, 0, 0, 0, 0}, make([]uint64, 8)) {
		t.Error("another's ChaCha20 is taken for SQLite's")
	}
}

func TestMySQL(t *testing.T) {
	p, put := memory(t)
	const at = 1<<20 + 512
	for _, w := range [][]uint64{{5, 7, mostMySQL, 1}, {mostMySQL, 7, mostMySQL, mostMySQLDouble}, {0, 0, mostMySQL, mostMySQLDouble}} {
		if isMySQL(w) {
			t.Error("taken for a generator: ", w)
		}
	}
	put(at, 5, 7, mostMySQL, mostMySQLDouble)
	if err := p.repair(target{kind: kindMySQL, at: at}); err != nil {
		t.Fatal(err)
	}
	if w, _ := p.words(at, 4); !isMySQL(w) || w[0] == 5 || w[1] == 7 {
		t.Error("not repaired: ", w)
	}
}

// putCode writes code that refers to these variables, among other bytes.
func putCode(p *process, at uint64, variables ...uint64) {
	code := fresh(40)
	for i, v := range variables {
		here := at + uint64(len(code)) + 4
		if i%2 == 1 { // an instruction with a number after the distance
			code = append(binary.LittleEndian.AppendUint32(code, uint32(v-here-1)), 0)
		} else {
			code = binary.LittleEndian.AppendUint32(code, uint32(v-here))
		}
		code = append(code, 0x48, 0x8b, 0x05)
	}
	p.mem.WriteAt(code, int64(at))
}

func TestKept(t *testing.T) {
	const code, table = 1<<20 + 4096, 2 << 20
	const name, state, number = table + 4096, table + 8192, table + 8192 + 64
	random := func(n int) (w []uint64) {
		b := fresh(n)
		for i := 0; i < n; i += 8 {
			w = append(w, binary.LittleEndian.Uint64(b[i:]))
		}
		return
	}
	for _, c := range []struct {
		what   string
		keeper int
		state  []uint64
		number uint64
		refers []uint64
		found  bool
		sure   bool
	}{
		{"Redis", 0, random(64), 1, []uint64{number, state, state + 16, state + 32, state + 48, number + 64}, true, true},
		{"Redis before its first", 0, make([]uint64, 8), 0, []uint64{number, state}, false, true},
		{"Redis that has another shape", 0, random(24), 1, []uint64{number, state}, false, false},
		{"Redis whose number is elsewhere", 0, random(64), 1, []uint64{state}, false, false},
		{"nginx", 1, append(random(16), 0, 0, 0, 0, 0, 0), 12, []uint64{number, state, state + 8}, true, true},
		{"nginx before its first", 1, make([]uint64, 8), 0, []uint64{number, state, state + 8}, false, true},
		{"Postgres", 2, append(random(16), 0, 0, 0, 0, 0, 0), 0, []uint64{state, state + 8}, true, true},
		{"Postgres that keeps nothing there", 2, random(64), 0, nil, false, false},
	} {
		p, put := memory(t)
		p.code = spans{{code, code + 4096}}
		put(state, c.state...)
		put(number, c.number)
		p.mem.WriteAt([]byte("request_id"), name)
		put(table+800, 10, name, 0, code+128)
		k := keeping{keeper: keepers[c.keeper], code: span{code + 128, code + 300}, variables: span{table, table + 65536}}
		putCode(p, code+128, c.refers...)
		found, sure := p.kept(k)
		if (found != nil) != c.found || sure != c.sure || found != nil && found.at != state {
			t.Error(c.what, found, sure)
			continue
		}
		if found == nil {
			continue
		}
		if err := p.repair(*found); err != nil {
			t.Error(c.what, err)
		}
		now, _ := p.words(state, 8)
		for i := range k.state / 8 {
			if now[i] == c.state[i] {
				t.Error(c.what, "was left as it was")
			}
		}
		if after, _ := p.words(number, 1); after[0] != c.number || k.state < 64 && now[k.state/8] != 0 {
			t.Error(c.what, "wrote next to it")
		}
		if err := p.repair(*found); err != errChanged {
			t.Error(c.what, "wrote what it did not find: ", err)
		}
	}
}

// TestKeptPHP has the two numbers where each PHP has them.
func TestKeptPHP(t *testing.T) {
	const code, table, heap = 1<<20 + 4096, 2<<20 + 4096, 2<<20 + 65536
	const state = 5 | 7<<32
	for _, c := range []struct {
		what        string
		long        uint64            // of its variable
		words       map[uint64]uint64 // what is where
		refers      []uint64
		at          uint64
		found, sure bool
	}{
		{"8.1", 0, map[uint64]uint64{table: state, table + 8: 1}, []uint64{table + 8, table, table + 4}, table, true, true},
		{"8.1 with the other variable of this name", 4, map[uint64]uint64{table: state, table + 8: 1}, []uint64{table + 8, table, table + 4}, table, true, true},
		{"8.1 before its first", 0, nil, []uint64{table + 8, table, table + 4}, 0, false, true},
		{"8.1 of another shape", 0, map[uint64]uint64{table: state, table + 8: 1}, []uint64{table + 8, table}, 0, false, false},
		{"8.1 with numbers that are too big", 0, map[uint64]uint64{table: 5 | phpSecond<<32, table + 8: 1}, []uint64{table + 8, table, table + 4}, 0, false, false},
		{"8.3", 32, map[uint64]uint64{table: heap, table + 8: 1, heap: 8, heap + 8: heap + 64, heap + 64: state}, nil, heap + 64, true, true},
		{"8.3 between two requests", 32, map[uint64]uint64{table: heap, heap: 8, heap + 8: heap + 64, heap + 64: state}, nil, 0, false, true},
		{"8.3 without a pointer", 32, map[uint64]uint64{table + 8: 1}, nil, 0, false, false},
		{"8.5", 2536, map[uint64]uint64{table: 1 | 1<<8, table + 24: state}, nil, table + 24, true, true},
		{"8.5 between two requests", 2536, map[uint64]uint64{table: 1 << 8, table + 24: state}, nil, 0, false, true},
		{"8.5 with 0 for a number", 2536, map[uint64]uint64{table: 1, table + 24: 7 << 32}, nil, 0, false, false},
		{"one that is still to come", 64, map[uint64]uint64{table: 1, table + 24: state}, nil, 0, false, false},
	} {
		p, put := memory(t)
		p.code, p.writable = spans{{code, code + 4096}}, spans{{2 << 20, 3 << 20}}
		for at, v := range c.words {
			put(at, v)
		}
		putCode(p, code+128, c.refers...)
		k := keeping{keeper: keepers[3], code: span{code + 128, code + 300}, variables: span{table, table + 4096}}
		if c.long > 0 {
			k.table = span{table, table + c.long}
		}
		found, sure := p.kept(k)
		if (found != nil) != c.found || sure != c.sure || found != nil && found.at != c.at {
			t.Error(c.what, found, sure)
			continue
		}
		if found == nil {
			continue
		}
		next, _ := p.words(c.at+8, 1)
		if err := p.repair(*found); err != nil {
			t.Error(c.what, err)
		}
		if now, _ := p.words(c.at, 2); now[0] == state || !isPHP(now[0]) || now[1] != next[0] {
			t.Errorf("%s: %x", c.what, now)
		}
		if err := p.repair(*found); err != errChanged {
			t.Error(c.what, "wrote what it did not find: ", err)
		}
	}
}

func TestLooksRandom(t *testing.T) {
	for range 1000 {
		if !looksRandom(fresh(16)) || !looksRandom(fresh(64)) {
			t.Fatal("random bytes do not look random")
		}
	}
	for _, not := range [][]byte{make([]byte, 16), []byte("aaaaaaaaaaaaaaaa"), binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, 0x7f3a12b4c5d8), 0x55d2a1b3c4e7)} {
		if looksRandom(not) {
			t.Errorf("%x looks random", not)
		}
	}
}

func TestEmpty(t *testing.T) {
	const variables, code, list = 1<<20 + 4096, 3 << 20, 2<<20 + 64
	p, put := memory(t)
	p.writable = spans{{1 << 20, 3 << 20}}
	empty := func() bool { return p.empty(span{variables, variables + 1024}, span{code, code + 4096}) }
	if empty() {
		t.Error("there is no list, and yet it is empty")
	}
	put(variables+80, list)
	put(list, variables+512, 0, 0, code+16, 0, 11, 2<<20+4096, 0, 0, list+56, list+56, 0, 0)
	if !empty() {
		t.Error("the empty list was not found")
	}
	put(list+9*8, 2<<20+8192, 2<<20+8192, 0, 1)
	if empty() {
		t.Error("a list with one generator is taken for empty")
	}
	put(list+9*8, list+56, list+56, 0, 0)
	put(variables+88, 2<<20+1024)
	put(2<<20+1024, variables+512, 0, 0, code+16, 0, 11, 2<<20+4096, 0, 0, 2<<20+8192, 2<<20+8192, 0, 1)
	if empty() {
		t.Error("one of two lists has a generator")
	}
}
