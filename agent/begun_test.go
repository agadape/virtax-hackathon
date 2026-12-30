package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// A program that has only just begun has used no random() yet, and the agent must say
// so at every moment: this one is let go on by some instructions at a time.
func TestJustBegun(t *testing.T) {
	name := "/bin/true"
	c := exec.Command(name)
	c.SysProcAttr = &syscall.SysProcAttr{Ptrace: true}
	runtime.LockOSThread() // only this thread may tell it to go on
	defer runtime.UnlockOSThread()
	if err := c.Start(); err != nil {
		t.Skip("it cannot be begun here: ", err)
	}
	pid := c.Process.Pid
	defer c.Process.Kill()
	var status syscall.WaitStatus
	syscall.Wait4(pid, &status, 0, nil)
	g := &guard{libraries: map[string]library{}}
	g.learnMakers()
	stops, known, unsure, steps := 0, 0, 0, 0
	for status.Stopped() {
		p, err := open(pid)
		if err != nil {
			t.Fatal(err)
		}
		g.judge(p)
		stops++
		for _, library := range p.cLibraries {
			known++
			if found, sure := p.cRandom(library); len(found) > 0 || !sure {
				if unsure++; unsure < 6 {
					maps, _ := os.ReadFile(fmt.Sprintf("/proc/%d/maps", pid))
					t.Errorf("after %d instructions: %v, sure %v, its data at %x\n%s", steps, found, sure, library.variables, strings.TrimSpace(string(maps)))
				}
			}
		}
		p.mem.Close()
		for range 150 {
			if err := syscall.PtraceSingleStep(pid); err != nil {
				t.Fatal(err)
			}
			if syscall.Wait4(pid, &status, 0, nil); !status.Stopped() {
				break
			}
			steps++
		}
	}
	t.Logf("%d instructions, %d looks, %d of them with a C library, %d unsure", steps, stops, known, unsure)
	if known < 20 {
		t.Skip("it has no C library that the agent knows")
	}
}
