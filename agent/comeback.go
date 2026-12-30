package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Where virtax tells the kernel in a machine what happened to it, on x86-64
// (worker/vmm/src/vm/comeback.rs and arch/x86_64/layout.rs). The agent reads it too.
const (
	comebackAt   = 0xd0000
	generationAt = 0xd1000
)

// A test has files of its own in the place of these.
var (
	physical = "/dev/mem"
	memo     = "/run/forkaudit.json"
)

// sign tells whether the machine was stopped, or its memory copied, since another
// was taken.
type sign struct {
	ID      []byte `json:"id"`      // another in each copy, and after the machine woke or moved, before any processor runs
	Resumes uint64 `json:"resumes"` // how often virtax let the machine go on after it had stopped it, as it does for a snapshot
	Counts  bool   `json:"counts"`  // whether it counts that
	Carried bool   `json:"carried"` // whether its memory was ever another machine's, or saved
}

func signNow() (s sign) {
	f, err := os.Open(physical)
	if err != nil || runtime.GOARCH != "amd64" {
		return
	}
	defer f.Close()
	id := make([]byte, 16)
	if _, err := f.ReadAt(id, generationAt); err == nil && !bytes.Equal(id, make([]byte, 16)) {
		s.ID = id
	}
	b, number := make([]byte, 120), binary.LittleEndian
	if _, err := f.ReadAt(b, comebackAt); err != nil || string(b[:8]) != "virtaxcb" || number.Uint32(b[8:]) != 1 {
		return
	}
	s.Carried = number.Uint32(b[12:]) != 0
	s.Resumes, s.Counts = number.Uint64(b[104:]), number.Uint32(b[96:])&1 != 0
	return
}

// saved is what must outlive the agent. When it dies, init starts it again after a
// second or more, in a machine that may be held, or that was copied meanwhile.
type saved struct {
	Boot   string `json:"boot"` // the same in a copy, and another when the machine was started anew
	Sign   sign   `json:"sign"`
	Mark   uint64 `json:"mark"`
	Forked bool   `json:"forked"`
	Config config `json:"config"`
	Report report `json:"report"`
}

func bootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

func (g *guard) save() {
	b, err := json.Marshal(saved{bootID(), g.sign, g.mark, g.forked, g.settings(), g.report})
	if err == nil {
		err = os.WriteFile(memo+".new", b, 0o600)
	}
	if err == nil {
		err = os.Rename(memo+".new", memo)
	}
	if err != nil {
		log.Printf("what the agent did cannot be written down: %v", err)
	}
}

// recall goes on from where an agent before this one ended. It comes when the
// agent can be called already: a snapshot before that is seen here, and one after
// that the agent is told of.
func (g *guard) recall() {
	defer g.save()
	var was saved
	if b, err := os.ReadFile(memo); err != nil || json.Unmarshal(b, &was) != nil || was.Boot != bootID() {
		g.sign = signNow()
		g.mark, _ = lastKernelMessage()
		if g.sign.Carried {
			g.note("this machine was copied, moved or woken before the agent began in it: if it is a copy, its programs may use copied values")
		}
		return
	}
	g.sign, g.mark, g.forked, g.report = was.Sign, was.Mark, was.Forked, was.Report
	g.configMu.Lock()
	if !g.given {
		g.config = was.Config
	}
	g.configMu.Unlock()
	g.note("the agent ended, and was started again")
	switch {
	case g.carried():
		g.forked, g.report.Copy = true, true
		freeze(time.Now().Add(time.Second))
		g.refuse("the agent was not running when this machine was copied or moved, and its programs may have used copied values")
		g.settle()
	case g.waits():
		g.holds++
		go g.letGo(g.holds, g.sign)
	case g.report.State == "refused":
		freeze(time.Now().Add(time.Second))
	default:
		thaw()
	}
}

// waits is whether the application is held for a snapshot of this machine.
func (g *guard) waits() bool {
	return !g.forked && (g.report.State == "held" || g.report.State == "refused")
}

// carried is whether the machine's memory became another machine's since the sign
// was taken, or the machine moved or woke, which looks the same in it.
func (g *guard) carried() bool {
	if g.sign.ID != nil {
		return !bytes.Equal(signNow().ID, g.sign.ID)
	}
	seen, err := reseededSince(g.mark)
	return seen || err != nil
}

// keepUp takes note of a move, which virtax tells the agent nothing of. An agent
// that is started later must not take it for a copy.
func (g *guard) keepUp() {
	if !g.mu.TryLock() {
		return
	}
	defer g.mu.Unlock()
	if g.sign.ID == nil || g.waits() || !g.carried() {
		return
	}
	g.sign = signNow()
	g.note("this machine moved, or was copied without virtax telling the agent: if it is a copy, its programs may use copied values")
	g.save()
}

// settle is the end of what was done in a copy, or in a machine that came back.
func (g *guard) settle() {
	g.sign = signNow()
	if last, err := lastKernelMessage(); err == nil {
		g.mark = last
	}
	log.Print(strings.Join(slices.Concat([]string{g.report.State}, g.report.Refusals, g.report.Warnings), "; "))
	if g.forked && g.report.State == "refused" {
		tellOwner("forkaudit: this copy does not run: " + strings.Join(g.report.Refusals, "; ") + "\n")
		// Started anew, it would show what it finds in its files.
		if g.settings().Refused == "end" && g.becomeAnother() {
			if err := end(); err != nil {
				g.refuse("the application cannot be ended: %v", err)
			} else {
				g.report.State = "ended"
			}
		}
	}
	g.save()
}

// tellOwner says something where the machine's program would, so that whoever
// asks why it is silent finds it in the machine's log.
func tellOwner(what string) {
	for _, pid := range applicationPids() {
		p, err := open(pid)
		if err != nil {
			continue
		}
		p.mem.Close()
		if p.inside != 1 {
			continue
		}
		if f, err := os.OpenFile(p.file("fd/2"), os.O_WRONLY|os.O_APPEND|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0); err == nil {
			f.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
			f.WriteString(what)
			f.Close()
		}
	}
}

// end ends every process of the application, frozen as it is. Then init does
// what the machine's owner wants when its program ends: it stops the machine, or
// starts the program anew, which has nothing that was copied.
func end() error {
	if err := os.WriteFile(group+"/cgroup.kill", []byte("1"), 0); err != nil {
		return err
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if left, err := os.ReadFile(group + "/cgroup.procs"); err != nil || len(left) == 0 {
			return errors.Join(err, thaw())
		}
	}
	return errors.New("it did not end in time")
}
