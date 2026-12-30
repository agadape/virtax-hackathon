package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func TestMakersIn(t *testing.T) {
	for text, want := range map[string]maker{
		"OpenSSL 3.5.10 5 Aug 2026":                                        {"OpenSSL 3.5.10", repaired},
		"OpenSSL 3.0.19  1 Sep 2025":                                       {"OpenSSL 3.0.19", repaired},
		"OpenSSL 4.1.1 1 Dec 2026":                                         {"OpenSSL 4.1.1", repaired},
		"OpenSSL 4.2.0 1 Apr 2027":                                         {"OpenSSL 4.2.0", secret},
		"OpenSSL 1.1.1w  11 Sep 2023":                                      {"OpenSSL 1.1.1w", secret},
		"OpenSSL 1.1.1 (compatible; BoringSSL)":                            {"BoringSSL", secret},
		"LibreSSL 3.9.2":                                                   {"LibreSSL 3.9", secret},
		"https://nodejs.org/download/release/v26.1.0/":                     {"Node 26", repaired},
		"unofficial-builds.nodejs.org/download/release/v27.0.0/":           {"Node 27", secret},
		"/index.crates.io-1949cf8c6b5b557f/rand-0.10.5/src/rngs/thread.rs": {"Rust's rand 0.10", repaired},
		"/vendor/rand-0.6.5/src/lib.rs":                                    {"Rust's rand 0.6", playful},
		"SQLite format 3\x002025-07-30 19:33:53 4d8adfb30e03f9cf27f800a2c1ba3c48fb4ca1b08b0f5ed59a4d5ecbf45e20a3": {"SQLite of 2025-07-30", repaired},
		"SQLite format 3\x002020-12-01 16:14:00 a26b6597e3ae272231b96f9982c3bcc17ddec2f2b6eb4df06a224b91089falt1": {"SQLite of 2020-12-01", playful},
	} {
		found := makersIn([]byte("needs OpenSSL 3 or OpenSSL later\x00" + text + "\x00"))
		if len(found) != 1 || found[0] != want {
			t.Errorf("%q: %v", text, found)
		}
	}
	for text, want := range map[string]int{"": 1, "OpenSSL 1.1.1 (compatible; BoringSSL)": 1, "AWS-LC 1.60": 0, "OpenSSL 3.5.10 5 Aug 2026": 1} {
		found := makersIn(append([]byte(text+"\x00"), boringMask...))
		if len(found) != want || want > 0 && (found[0].name == "BoringSSL") == strings.HasPrefix(text, "OpenSSL 3") || want > 0 && found[0].is != repaired {
			t.Errorf("%q and what BoringSSL has: %v", text, found)
		}
	}
	if found := makersIn([]byte("OpenSSL is not here, nor LibreSSL, nor what writes SQLite format 3\x00 in 2025-07-30 19:33:53 ")); len(found) != 0 {
		t.Error(found)
	}
}

func TestExported(t *testing.T) {
	files, _ := filepath.Glob("/usr/lib/*/libcrypto.so.3")
	if len(files) == 0 {
		t.Skip("there is no OpenSSL here")
	}
	whole, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	functions, variables, zeros, code, _ := exported(whole, "nothing", makesKeys[0])
	if at := functions[makesKeys[0]]; at.to < at.from+100 {
		t.Error("the function that makes keys was not found: ", at)
	}
	if variables.from <= functions[makesKeys[0]].to || variables.to <= variables.from {
		t.Error("its variables were not found: ", variables)
	}
	if zeros.from <= variables.from || zeros.to != variables.to || zeros.to <= zeros.from {
		t.Error("those that begin as 0 were not found: ", zeros)
	}
	if all, _, _, _, _ := exported(whole, makesKeys...); len(all) != len(makesKeys) {
		t.Error("of those that make keys only these were found: ", all)
	}
	if functions["nothing"] != (span{}) {
		t.Error("found what is not there")
	}
	if len(code) != 1 || code[0].from+code[0].size > uint64(len(whole)) {
		t.Error("its code was not found: ", code)
	}
	if functions, _, _, _, _ := exported([]byte("no program"), makesKeys...); len(functions) != 0 {
		t.Error("found a function in no program")
	}
}

func TestXoshiro(t *testing.T) {
	turn, move, last, more := "\x48\xC1\xC2\x17", "\x48\xC1\xE6\x11", "\x49\xC1\xC0\x2D", "\x48\x31\xC7\x49\x01\xD8"
	for code, want := range map[string]bool{
		turn + more + move + more + last:                          true,
		more + move + last + more + turn:                          true,
		turn + move + more + "\x49\xC1\xC8\x13":                   true, // 19 to the right
		turn + more + move + more:                                 false,
		turn + more + move + strings.Repeat(more, 16) + last:      false,
		"\x48\xC1\xE2\x17" + move + last + "\x48\xC1\xC2\x16\xC1": false,
	} {
		if xoshiro([]byte(code)) != want {
			t.Errorf("%x: %v", code, !want)
		}
	}
}

func TestPlaysIn(t *testing.T) {
	number := func(n ...uint64) string { return string(bytesOf(n)) }
	of := rustPlays[0]
	for text, want := range map[string]int{
		number(of.numbers[0]) + "code" + number(of.numbers[1]):                       1,
		number(of.numbers[0]) + "code" + number(of.numbers[1], of.third):             0, // a hash
		number(of.numbers[0]) + "/fastrand-2.3.0/" + number(of.numbers[1], of.third): 1, // both
		number(of.numbers[0]): 0,
		number(rustPlays[2].numbers[1]) + "\x48\xB8" + number(rustPlays[2].numbers[0]): 1,
	} {
		if names := playsIn([]byte(text)); len(names) != want {
			t.Errorf("%q: %v", text, names)
		}
	}
}

func TestZero(t *testing.T) {
	p, put := memory(t)
	const at = 1 << 20
	bss := span{at + 4, at + 1024}
	if !p.zero(bss) || p.zero(span{at, at}) {
		t.Error("what was never written to is not taken for that")
	}
	put(at+32, math.MaxUint64, 0, 0, at+4096, 0x7f8, 0)
	if !p.zero(bss) {
		t.Error("what GCC writes is taken for the library's")
	}
	put(at+80, 1)
	if p.zero(bss) {
		t.Error("what the library writes is not seen")
	}
	put(at+80, 0)
	put(at+32, 1)
	if p.zero(bss) {
		t.Error("what the library writes at the beginning is not seen")
	}
}

// Node 20 and 24 have two parts that are code, each of them moved further.
func TestMoved(t *testing.T) {
	l := library{code: []part{{0x1000, 0x2345, 0x400000}, {0x3345, 0x5000, 0x401000}}}
	const by = 0x7f0000000000
	for _, c := range []struct{ offset, wants uint64 }{{0x1000, 0x401000}, {0x2000, 0x402000}, {0x3000, 0x404000}, {0x5000, 0x406000}} {
		if got := l.moved(c.offset, by+c.wants); got != by {
			t.Errorf("what is at %x of the file was moved by %x", c.offset, got)
		}
	}
}

// TestHollow makes a file as .NET does, as long as all of a computer's memory, and
// asks for it in the way that the agent comes to one.
func TestHollow(t *testing.T) {
	name := []byte("doublemapper\x00")
	made := func(long int64, written int) string {
		fd, _, no := syscall.Syscall(319, uintptr(unsafe.Pointer(&name[0])), 0, 0) // memfd_create
		if no != 0 {
			t.Skip("no such file here: ", no)
		}
		t.Cleanup(func() { syscall.Close(int(fd)) })
		if err := syscall.Ftruncate(int(fd), long); err != nil {
			t.Fatal(err)
		}
		if _, err := syscall.Pwrite(int(fd), make([]byte, written), 0); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("/proc/self/fd/%d", fd)
	}
	if path := made(1<<40, 1<<20); !hollow(path) {
		t.Error("the agent would read what is nearly empty")
	} else if _, err := readLibrary(path, 1<<40); err == nil {
		t.Error("the agent reads a file of any length")
	}
	if hollow(made(1<<20, 1<<20)) {
		t.Error("a program in memory would not be read")
	}
	if self, err := os.Executable(); err != nil || hollow(self) {
		t.Error("a file on a disk would not be read", err)
	}
}
