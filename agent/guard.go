package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	hookBudget   = 4 * time.Second // init waits 5 s for a hook, then the snapshot is taken without its answer
	freezeBudget = 500 * time.Millisecond
	reseedBudget = 3 * time.Second
	// A machine that was captured without the host tool is let go after this:
	// long after the snapshot, which virtax takes as soon as the hook answers.
	unattended = 15 * time.Second

	// How long the application goes on before another look at it: until random
	// bytes are made, or until a module is loaded.
	soon = 500 * time.Microsecond
	then = 50 * time.Millisecond
)

type config struct {
	Strict bool     `json:"strict"` // refuse where the agent would only warn
	Keep   []string `json:"keep"`   // "v8-math", "python-random", "mysql-rand", "postgres-random": left as they were copied
}

// report is what the agent did, for the host and for people.
type report struct {
	State     string         `json:"state"` // idle, held, released, protected, partial, refused
	Copy      bool           `json:"copy"`
	Because   string         `json:"because,omitempty"` // why it was released
	Refusals  []string       `json:"refusals,omitempty"`
	Warnings  []string       `json:"warnings,omitempty"`
	Notes     []string       `json:"notes,omitempty"`
	Found     map[string]int `json:"found,omitempty"`
	Repaired  map[string]int `json:"repaired,omitempty"`
	Kept      map[string]int `json:"kept,omitempty"`
	Libraries []string       `json:"libraries,omitempty"`
	Processes int            `json:"processes"`
	Looks     int            `json:"looks"` // how often it was stopped to find a good moment
	ScannedMB int            `json:"scannedMB"`
	FreezeMs  float64        `json:"freezeMs"`
	ScanMs    float64        `json:"scanMs"`
	ReseedMs  float64        `json:"reseedMs"`
	RepairMs  float64        `json:"repairMs"`
}

type guard struct {
	mu     sync.Mutex
	config config
	report report
	mark   uint64 // the kernel log's last message before the snapshot
	id     string // the machine's generation id before the snapshot
	holds  int    // how many times it was held
	held   []target
	busy   map[int]nature // by pid, of those where a thread may be at a bad moment
	forked bool           // this memory was copied since it was held

	libraryMu sync.Mutex
	libraries map[string]library // by file
}

func ms(since time.Time) float64 { return float64(time.Since(since).Microseconds()) / 1000 }

func (g *guard) now() report { g.mu.Lock(); defer g.mu.Unlock(); return g.report }

func (g *guard) configure(raw []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var c config
	if len(raw) == 0 || json.Unmarshal(raw, &c) == nil {
		g.config = c
	}
}

func (g *guard) refuse(format string, a ...any) {
	g.report.State = "refused"
	g.report.Refusals = append(g.report.Refusals, fmt.Sprintf(format, a...))
}

func (g *guard) warn(format string, a ...any) {
	g.report.Warnings = append(g.report.Warnings, fmt.Sprintf(format, a...))
}

func (g *guard) note(format string, a ...any) {
	g.report.Notes = append(g.report.Notes, fmt.Sprintf(format, a...))
}

// beforeCapture freezes the application and, while it is still, finds every
// generator. A fork has the same addresses, so it need not look again.
func (g *guard) beforeCapture() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.forked && g.report.State == "refused" {
		return // a copy of an unsafe copy is no safer
	}
	g.forked, g.id = false, generation()
	g.holds++
	go g.releaseUnattended(g.holds)
	g.hold(time.Now().Add(hookBudget))
}

// hold stops the application where all of its generators can be found and none
// is in use. When it came at a bad moment it lets it go on to another, as long as
// it can be stopped again before the deadline. To look through its memory may take
// longer: then the snapshot is taken meanwhile, and the machine and each copy go on
// looking by themselves, where nothing of the application runs before that is done.
func (g *guard) hold(deadline time.Time) {
	last := deadline.Add(-freezeBudget)
	for looks := 1; ; looks++ {
		wait := g.look(deadline)
		g.report.Looks = looks
		if wait == 0 || time.Now().Add(wait).After(last) {
			return
		}
		// What was found now serves to know a better moment. There it must all be
		// found again, for the application went on.
		for again, held := true, g.byProcess(); again && time.Now().Before(last); looks++ {
			if thaw() != nil {
				return
			}
			time.Sleep(wait)
			if _, err := freeze(deadline); err != nil {
				break
			}
			again, wait = false, soon
			for pid, nature := range g.busy {
				if p, err := open(pid); err == nil {
					p.nature = nature
					again = p.inUse(held[pid]) != "" || p.making != "" || again
					p.mem.Close()
				}
			}
		}
	}
}

// byProcess is all that was found, by process.
func (g *guard) byProcess() map[int][]target {
	all := map[int][]target{}
	for _, t := range g.held {
		all[t.pid] = append(all[t.pid], t)
	}
	return all
}

// look freezes the application and finds its generators. It answers how long to
// let it go on when it came at a bad moment, and another would do.
func (g *guard) look(deadline time.Time) (wait time.Duration) {
	g.report = report{State: "held", Found: map[string]int{}}
	g.held, g.busy = nil, map[int]nature{}
	mark, err := lastKernelMessage()
	if err != nil {
		g.refuse("the kernel log cannot be read: %v", err)
	}
	g.mark = mark
	start := time.Now()
	pids, err := freeze(deadline)
	g.report.FreezeMs, g.report.Processes = ms(start), len(pids)
	if err != nil {
		g.refuse("the application cannot be frozen: %v", err)
		return 0
	}
	start = time.Now()
	for _, pid := range pids {
		p, err := open(pid)
		if errors.Is(err, errEnded) {
			continue
		}
		if err != nil {
			g.refuse("process %d cannot be read: %v", pid, err)
			continue
		}
		knows, sure := g.judge(p)
		targets, read, err := p.scan()
		for _, k := range p.keeps {
			if t, sure := p.kept(k); t != nil {
				targets = append(targets, *t)
			} else if !sure {
				g.warn("process %d (%s): the agent did not find what %s keeps", pid, filepath.Base(p.exe), k.kind)
			}
		}
		use := p.inUse(targets)
		if len(targets)+len(p.keys)+len(p.unnamed) > 0 {
			g.busy[pid] = p.nature
		}
		if use == "" && p.chacha {
			use = "SQLite was making random bytes"
		}
		p.mem.Close()
		if err != nil {
			g.refuse("process %d was not read whole: %v", pid, err)
		}
		for _, doubt := range p.doubts { // it may still be loading what the agent looks for
			wait = then
			g.refuse("process %d: %v", pid, doubt)
		}
		if p.making != "" { // it was not found, for it is not as it should be
			wait = max(wait, soon)
			g.refuse("process %d: %s whenever it was stopped", pid, p.making)
		} else if use != "" {
			wait = max(wait, soon)
			g.warn("process %d: %s whenever it was stopped, and what that gives may be the same in every copy", pid, use)
		}
		g.report.ScannedMB += int(read >> 20)
		g.held = append(g.held, targets...)
		has := count(targets)
		for kind, n := range has {
			g.report.Found[kind] += n
		}
		if knows["Node"] && has[kindInt] == 0 {
			g.note("process %d has not loaded Node's crypto module", pid)
		}
		if p.javascript && !knows["Node"] {
			g.warn("process %d runs JavaScript, but in no Node the agent knows", pid)
		}
		if p.unseeded {
			g.warn("process %d: Math.random may repeat in a JavaScript context first used after the fork", pid)
		}
		slices.Sort(p.strangers)
		for _, name := range p.strangers {
			g.warn("process %d may keep random bytes ready in its variable %q, which the agent does not know", pid, name)
		}
		if len(targets) == 0 && !sure {
			g.warn("process %d (%s) has nothing the agent knows", pid, filepath.Base(p.exe))
		}
		if knows["OpenSSL"] && has[kindOpenSSL] == 0 {
			g.note("process %d has not used its OpenSSL's generator", pid)
		}
	}
	g.report.ScanMs = ms(start)
	if time.Now().After(deadline) {
		g.note("its memory took longer to look through than virtax waits")
	}
	if g.config.Strict && len(g.report.Warnings) > 0 {
		g.refuse("strict: %d warnings", len(g.report.Warnings))
	}
	return wait
}

// count is how many generators of each kind there are, without their old copies.
func count(targets []target) map[string]int {
	n, known := map[string]int{}, map[string]bool{}
	for _, t := range targets {
		if whose := fmt.Sprint(t.kind, t.pid, " ", t.of); !known[whose] {
			known[whose] = true
			n[t.kind]++
		}
	}
	return n
}

// keeps is whether the owner wants this kind copied as it is, which only a
// generator that makes no secrets can be.
func (g *guard) keeps(kind string) bool {
	if kind == kindSeed {
		kind = kindV8
	}
	return slices.Contains([]string{kindV8, kindPython, kindMySQL, kindPostgres}, kind) && slices.Contains(g.config.Keep, kind)
}

// afterFork runs in the copy: nothing of the application has run yet.
func (g *guard) afterFork() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.forked, g.report.Copy = true, true
	if !frozen() {
		freeze(time.Now().Add(time.Second))
		g.refuse("the application was not frozen when this machine was copied, and may have used copied values")
	}
	start := time.Now()
	err := waitForReseed(g.mark, start.Add(reseedBudget))
	g.report.ReseedMs = ms(start)
	if err != nil {
		g.refuse("%v", err)
	}
	if g.report.State == "refused" {
		return
	}
	g.repairHeld()
	if g.report.State == "refused" {
		return
	}
	if err := thaw(); err != nil {
		g.refuse("the application cannot be thawed: %v", err)
		return
	}
	g.report.State = "protected"
	if len(g.report.Warnings) > 0 { // what is known was repaired, and there is more
		g.report.State = "partial"
	}
}

// repairHeld gives every generator that was found fresh state, but those the
// owner wants to keep.
func (g *guard) repairHeld() {
	start := time.Now()
	var kept, repaired []target
	for pid, targets := range g.byProcess() {
		p, err := open(pid)
		if err != nil {
			g.refuse("process %d cannot be written: %v", pid, err)
			continue
		}
		for _, t := range targets {
			if g.keeps(t.kind) {
				kept = append(kept, t)
				continue
			}
			if err := p.repair(t); err != nil {
				g.refuse("process %d, %s at %x: %v", pid, t.kind, t.at, err)
				continue
			}
			repaired = append(repaired, t)
		}
		p.mem.Close()
	}
	g.report.Repaired, g.report.Kept = count(repaired), count(kept)
	g.report.RepairMs = ms(start)
}

// afterWake is the same machine going on after a hibernation, not a copy.
func (g *guard) afterWake() {
	g.mu.Lock()
	defer g.mu.Unlock()
	thaw()
	g.report.State = "released"
}

// copied is whether this memory was copied since it was held, also before the
// hook that tells it.
func (g *guard) copied() bool {
	if g.forked || g.id != "" && generation() != g.id {
		return true
	}
	seen, err := reseededSince(g.mark)
	return seen || err != nil
}

func (g *guard) releaseUnattended(hold int) {
	time.Sleep(unattended)
	g.mu.Lock()
	current := g.holds == hold && (g.report.State == "held" || g.report.State == "refused")
	g.mu.Unlock()
	if current {
		g.release("nobody asked in time")
	}
}

// release lets the machine that was captured go on, once the snapshot has been
// taken. A copy never obeys it: only the hook that repairs it lets it go.
func (g *guard) release(because string) report {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.report.State == "idle" || g.report.State == "released" || g.copied() {
		return g.report
	}
	g.report.Because = because
	if err := thaw(); err != nil {
		g.warn("thaw: %v", err)
	}
	g.report.State = "released"
	return g.report
}
