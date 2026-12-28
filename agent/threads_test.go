package main

import (
	"encoding/binary"
	"testing"
)

// A thread's stack has what its innermost function put there, then the frames of
// three callers. V8 made two pages of code, and the first names the module.
func TestUses(t *testing.T) {
	const sp, first, second, third, last = 1 << 20, 1<<20 + 256, 1<<20 + 4096, 1<<20 + 8192, 1<<20 + 12288
	const file, made, random, keys, unnamed, mixer = 5 << 20, 3 << 20, 5<<20 + 8*page, 5<<20 + 16*page, 5<<20 + 32*page, 5<<20 + 64*page
	const module, native, yes = 2<<20 + 1, 2<<20 + 8193, 2<<20 + 12289
	const function, about, text = 2<<20 + 16385, 2<<20 + 16513, 2<<20 + 16641
	for _, c := range []struct {
		name    string
		pc      uint64 // where it goes on
		back    uint64 // where the first caller does
		word    uint64 // something else, between the first frame and the second
		deep    uint64 // something else, further up
		frame   uint64 // where a frame is that was left there by OpenSSL's generator
		math    bool   // Math.random is near the top
		left    uint64 // how many numbers that has
		sleeps  bool
		ended   bool // the module is what is left of another thread
		filling bool // new bytes are on their way to the module
		python  bool // nothing keeps frames, though ctypes may have made code
		live    bool
		use     bool
	}{
		{name: "elsewhere"},
		{name: "in the module, or called by it", word: module, live: true},
		{name: "asleep there", word: module, sleeps: true, live: true},
		{name: "in what is left of a module", word: module, ended: true},
		{name: "in code that may have the module's in it", pc: made + 2000, live: true},
		{name: "in what such code called", back: made + 2000, live: true},
		{name: "in code that V8 made of something else", pc: made + v8Page + 64, back: made + v8Page + 640},
		{name: "with new bytes on their way", filling: true, live: true},
		{name: "with new bytes on their way to what is left of a module", filling: true, ended: true},
		{name: "in Math.random, with numbers left", math: true, left: 3},
		{name: "in Math.random, with none left", math: true, use: true},
		{name: "asleep, with that left on the stack", math: true, sleeps: true},
		{name: "in OpenSSL's generator", pc: random + 100, use: true},
		{name: "in what OpenSSL's generator called", back: random + 100, use: true},
		{name: "asleep in what OpenSSL's generator called", back: random + 100, sleeps: true},
		{name: "in what makes a key", back: keys + 100, use: true},
		{name: "in what makes a key, in Python, with much on the stack", deep: keys + 100, python: true, use: true},
		{name: "above a word left by what makes a key", deep: keys + 100},
		{name: "in an OpenSSL that does not name what makes keys", pc: unnamed + 100, use: true},
		{name: "asleep in one", pc: unnamed + 100, sleeps: true},
		{name: "in a ChaCha of Rust's", pc: mixer + 100, python: true, use: true},
		{name: "asleep in one of Rust's", pc: mixer + 100, python: true, sleeps: true},
		{name: "above a word left by OpenSSL's generator", word: random + 100},
		{name: "above a frame left by OpenSSL's generator", frame: second + 512},
		{name: "where a frame left by OpenSSL's generator may be in use", frame: first + 512, use: true},
		{name: "in Python, where nothing tells what was left", word: random + 100, python: true, use: true},
	} {
		p, put := memory(t)
		p.code = spans{{file, file + 1<<20}}
		p.nature = nature{node: !c.python, keys: spans{{keys, keys + page}}, unnamed: spans{{unnamed, unnamed + page}}, mixers: spans{{mixer, mixer + page}}}
		p.made = spans{{made, made + 2*v8Page}}
		if c.pc == 0 {
			c.pc = file + 32
		}
		if c.back == 0 {
			c.back = file + 64
		}
		put(first, second, c.back)
		put(second, third, file+96)
		put(third, last, file+128)
		put(first+128, c.word)
		put(second+1024, c.deep)
		if c.frame != 0 {
			put(c.frame, third, random+100)
		}
		if c.math {
			put(sp+40, function, native)
		}
		p.mem.WriteAt(binary.LittleEndian.AppendUint64(nil, module), made+100001)
		put(native-1, aMap, smi(300))
		put(native+799, smi(c.left))
		put(function-1, aMap, aMap, aMap, 0, about)
		put(about-1, aMap, 0, text)
		put(text-1, aMap, 6<<32, binary.LittleEndian.Uint64([]byte("random\x00\x00")))
		put(yes-1, aMap, 0x3FF0000000000000, aMap, smi(1))
		if c.filling {
			put(4<<20-8, yes)
		}
		found := []target{
			{kind: kindInt, context: module, ended: c.ended, filling: 4<<20 - 8}, {kind: kindV8, left: native + 799},
			{kind: kindUUID, context: module, ended: c.ended}, {kind: kindOpenSSL, code: span{random, random + page}},
		}
		use := p.uses([]thread{{sp: sp, pc: c.pc, computing: !c.sleeps}}, found) + p.making
		if found[0].live != c.live || found[2].live != (c.live && !c.filling) || (use != "") != c.use {
			t.Errorf("%s: %v %v %q", c.name, found[0].live, found[2].live, use)
		}
	}
}
