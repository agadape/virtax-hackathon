package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRegisters asks a program that computes, many times: one of its registers points
// to its stack, and it goes on as if nothing was.
func TestRegisters(t *testing.T) {
	program := exec.Command("sh", "-c", "while :; do :; done")
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	defer program.Wait()
	defer program.Process.Kill()
	time.Sleep(50 * time.Millisecond)
	p, err := open(program.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer p.mem.Close()
	for range 100 {
		has, err := registers(program.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		if len(has) < 40 || !slices.ContainsFunc(has[:40], p.writable.has) {
			t.Fatalf("it has %x", has)
		}
	}
	about, _ := os.ReadFile(p.file("status"))
	if s := string(about); !strings.Contains(s, "TracerPid:\t0\n") || !strings.Contains(s, "State:\tR") {
		t.Errorf("it does not go on: %s", s)
	}
	if _, err := registers(1 << 30); err == nil {
		t.Error("a thread that is not there has registers")
	}
}
