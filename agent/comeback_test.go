package main

import (
	"encoding/binary"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var held = flag.Bool("held", false, "hold and let go the program in another container, with virtax's words made up")

// machine has what virtax and the kernel tell in files of the test's own.
type machine struct {
	t    *testing.T
	page *os.File
}

func newMachine(t *testing.T) machine {
	dir := t.TempDir()
	was := []string{physical, memo, kmsg}
	t.Cleanup(func() { physical, memo, kmsg = was[0], was[1], was[2]; thaw() })
	physical, memo, kmsg = filepath.Join(dir, "physical"), filepath.Join(dir, "memo"), filepath.Join(dir, "kmsg")
	os.WriteFile(kmsg, []byte("6,100,1000,-;booted\n"), 0o600)
	f, err := os.Create(physical)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	f.WriteAt([]byte("virtaxcb\x01"), comebackAt)
	f.WriteAt([]byte{1}, comebackAt+96)
	f.WriteAt(make([]byte, 24), comebackAt+100)
	m := machine{t, f}
	m.carry()
	return m
}

func (m machine) resume(times uint64) {
	m.page.WriteAt(binary.LittleEndian.AppendUint64(nil, times), comebackAt+104)
}

// carry is what a copy, and a machine that moved or woke, finds.
func (m machine) carry() { m.page.WriteAt(fresh(16), generationAt) }

func (m machine) reseed() {
	os.WriteFile(kmsg, []byte("6,200,2000,-;random: crng reseeded due to virtual machine fork\n"), 0o600)
}

func (m machine) agent() *guard {
	g := &guard{report: report{State: "idle"}, libraries: map[string]library{}}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.recall()
	return g
}

// must waits a moment until the agent is in this state and the program runs or not.
func (m machine) must(when string, g *guard, state string, runs bool) {
	m.t.Helper()
	for range 100 {
		if g.now().State == state && frozen() != runs {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.t.Errorf("%s: %+v, frozen: %v", when, g.now(), frozen())
}

func TestSign(t *testing.T) {
	m := newMachine(t)
	first := signNow()
	m.resume(7)
	if now := signNow(); len(first.ID) != 16 || !first.Counts || first.Carried || now.Resumes != 7 || string(now.ID) != string(first.ID) {
		t.Error(first, now)
	}
	m.page.WriteAt([]byte{2}, comebackAt+8)
	if now := signNow(); now.Counts || now.ID == nil {
		t.Error("it reads a page it does not know: ", now)
	}
	physical += "x"
	if now := signNow(); now.Counts || now.ID != nil {
		t.Error("it reads what is not there: ", now)
	}
}

func TestHeld(t *testing.T) {
	if !*held {
		t.Skip("needs a program in another container")
	}
	t.Run("the source", func(t *testing.T) {
		m := newMachine(t)
		g := m.agent()
		g.beforeCapture()
		m.must("held", g, "held", false)
		time.Sleep(200 * time.Millisecond)
		m.must("still held", g, "held", false)
		m.resume(1)
		m.must("the snapshot is taken", g, "released", true)
		if r := g.now(); r.Because != "the snapshot is taken" || r.HeldMs < 200 || r.HeldMs > 1000 || r.HeldAt == 0 {
			t.Errorf("%+v", r)
		}
		g.beforeCapture()
		m.must("held again", g, "held", false)
		m.resume(2)
		m.must("let go again", g, "released", true)
	})
	t.Run("a copy", func(t *testing.T) {
		m := newMachine(t)
		g := m.agent()
		g.beforeCapture()
		m.carry()
		m.resume(1)
		time.Sleep(50 * time.Millisecond)
		m.must("before its hook", g, "held", false)
		m.reseed()
		g.afterFork()
		m.must("repaired", g, "protected", true)
		g = m.agent()
		m.must("the agent began again", g, "protected", true)
	})
	t.Run("not told before", func(t *testing.T) {
		m := newMachine(t)
		g := m.agent()
		m.carry()
		m.reseed()
		g.afterFork()
		m.must("a copy", g, "refused", false)
		m.carry()
		g.afterWake()
		m.must("it slept and woke", g, "refused", false)
		g = m.agent()
		m.must("the agent began again", g, "refused", false)
		if notes := strings.Join(g.now().Notes, "; "); !strings.Contains(notes, "started again") {
			t.Error(notes)
		}
	})
	t.Run("ended while it held", func(t *testing.T) {
		m := newMachine(t)
		m.agent().beforeCapture()
		g := m.agent()
		time.Sleep(50 * time.Millisecond)
		m.must("before the snapshot", g, "held", false)
		m.resume(1)
		m.must("after it", g, "released", true)

		m.agent().beforeCapture()
		m.resume(2)
		m.must("the snapshot was taken meanwhile", m.agent(), "released", true)

		m.agent().beforeCapture()
		m.carry()
		g = m.agent()
		m.must("a copy", g, "refused", false)
		m.reseed()
		g.afterFork()
		m.must("its hook", g, "refused", false)
	})
	t.Run("ended before the snapshot", func(t *testing.T) {
		m := newMachine(t)
		m.agent()
		m.must("nothing happened", m.agent(), "idle", true)
		m.carry()
		m.must("a copy", m.agent(), "refused", false)
	})
	t.Run("moved", func(t *testing.T) {
		m := newMachine(t)
		g := m.agent()
		m.carry()
		g.keepUp()
		m.must("moved", g, "idle", true)
		m.must("and the agent began again", m.agent(), "idle", true)
	})
	t.Run("woke", func(t *testing.T) {
		m := newMachine(t)
		g := m.agent()
		g.beforeCapture()
		m.carry()
		g.afterWake()
		m.must("woke", g, "released", true)
		m.must("and the agent began again", m.agent(), "released", true)
	})
	t.Run("failed", func(t *testing.T) {
		m := newMachine(t)
		g := m.agent()
		g.safely(func() { g.beforeCapture(); panic("a test") })
		m.must("failed", g, "refused", false)
		m.resume(1)
		m.must("the snapshot is taken", g, "released", true)
	})
	t.Run("the program is ended", func(t *testing.T) { // and with it the container: this must be the last
		m := newMachine(t)
		g := m.agent()
		g.configure([]byte(`{"refused":"end"}`))
		m.carry()
		g.afterFork()
		m.must("a copy", g, "ended", true)
		for range 100 {
			if len(applicationPids()) == 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Error("it goes on: ", applicationPids())
	})
}

// virtax tells the agent of a copy only if it takes its settings within five seconds,
// and to look through the memory can take longer.
func TestConfigure(t *testing.T) {
	m := newMachine(t)
	g := m.agent()
	g.mu.Lock() // as while it looks
	done := make(chan bool)
	go func() { g.configure([]byte(`{"strict":true}`)); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		g.mu.Unlock()
		t.Fatal("it waited until the agent had looked through the memory")
	}
	g.mu.Unlock()
	<-done
	if !g.settings().Strict {
		t.Error("it was not taken")
	}
	kept := func() bool { b, _ := os.ReadFile(memo); return strings.Contains(string(b), `"strict":true`) }
	for i := 0; i < 200 && !kept(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !kept() {
		t.Error("it was not written down")
	}
	if g = m.agent(); !g.settings().Strict {
		t.Error("the agent forgot it when it began again")
	}
	g = &guard{report: report{State: "idle"}, libraries: map[string]library{}}
	g.mu.Lock()
	g.configure(nil) // before it has recalled what was
	g.recall()
	g.mu.Unlock()
	if g.settings().Strict {
		t.Error("what was before counts for more than what is said now")
	}
	time.Sleep(100 * time.Millisecond) // until it is written down
}
