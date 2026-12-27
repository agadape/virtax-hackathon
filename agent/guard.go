package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

const (
	hookBudget   = 4 * time.Second // init waits 5 s for a hook, then the snapshot is taken without its answer
	freezeBudget = 500 * time.Millisecond
	reseedBudget = 3 * time.Second
	aheadBudget  = 2 * time.Second // to look while the application runs, which must be held before the hook's time is over
	// A machine is let go after this when nothing says that the snapshot is taken:
	// long after it, for virtax takes it as soon as the hook answers.
	unattended = 15 * time.Second

	// How long the application goes on before another look at it: until random
	// bytes are made, or until a module is loaded.
	soon = 500 * time.Microsecond
	then = 50 * time.Millisecond
)

type config struct {
	Strict bool     `json:"strict"` // refuse where the agent would only warn
	Keep   []string `json:"keep"`   // "v8-math", "python-random", "mysql-rand", "postgres-random", "c-random": left as they were copied
	// What becomes of the application in a copy that must not run: with "end" it is
	// ended, and else it stays frozen, so that one can look at it.
	Refused string `json:"refused"`
	// Where the memory is looked through: with "copies" in each copy, so that the
	// machine that is captured need not stand still for it.
	Look string `json:"look"`
}

// report is what the agent did, for the host and for people.
type report struct {
	Agent     string         `json:"agent"`
	State     string         `json:"state"` // idle, held, released, protected, partial, refused, ended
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
	AheadMs   float64        `json:"aheadMs,omitempty"` // for how long it was looked through while the application ran
	HeldAt    int64          `json:"heldAt,omitempty"` // when it was stopped for the snapshot, in ms since 1970
	HeldMs    float64        `json:"heldMs,omitempty"` // and for how long, in the machine that was captured
	FreezeMs  float64        `json:"freezeMs"`
	ScanMs    float64        `json:"scanMs"`
	ReseedMs  float64        `json:"reseedMs"`
	RepairMs  float64        `json:"repairMs"`
}

type guard struct {
	mu     sync.Mutex
	config config
	report report
	mark   uint64    // the kernel log's last message before the snapshot
	sign   sign      // and what virtax told
	holds  int       // how many times it was held
	since  time.Time // when it was stopped
	held   []target
	busy   map[int]nature // by pid, of those where a thread may be at a bad moment
	java   bool           // there is one
	forked bool           // this memory was copied since it was held
	unseen bool           // it was held without a look through all of its memory: each copy has to

	libraryMu sync.Mutex
	libraries map[string]library // by file
}

func ms(since time.Time) float64 { return float64(time.Since(since).Microseconds()) / 1000 }

func (g *guard) now() report {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.report
	r.Agent = version
	return r
}

func (g *guard) configure(raw []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var c config
	if len(raw) == 0 || json.Unmarshal(raw, &c) == nil {
		g.config = c
		g.save()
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
	if note := fmt.Sprintf(format, a...); !slices.Contains(g.report.Notes, note) {
		g.report.Notes = append(g.report.Notes, note)
	}
}

// beforeCapture freezes the application and, while it is still, finds every
// generator. A fork has the same addresses, so it need not look again.
func (g *guard) beforeCapture() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.forked && g.report.State == "refused" {
		return // a copy of an unsafe copy is no safer
	}
	g.forked, g.unseen, g.sign, g.report = false, false, signNow(), report{State: "held"}
	g.save()
	g.holds++
	go g.letGo(g.holds, g.sign)
	g.hold(time.Now().Add(hookBudget))
}

// hold stops the application where all of its generators can be found and none
// is in use. When it came at a bad moment it lets it go on to another, as long as
// it can be stopped again before the deadline. To look through its memory may take
// longer: then the snapshot is taken meanwhile, and the machine and each copy go on
// looking by themselves, where nothing of the application runs before that is done.
func (g *guard) hold(deadline time.Time) {
	last := deadline.Add(-freezeBudget)
	if g.config.Look == "copies" {
		g.holdBriefly(deadline, last)
		return
	}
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

// holdBriefly looks for the generators while the application runs, which may miss
// some, or take for one what no longer is. That serves only to know a good moment.
// There it is held, and lookInCopy finds what is really there.
func (g *guard) holdBriefly(deadline, last time.Time) {
	start := time.Now()
	g.report.Found = map[string]int{}
	g.held, g.busy, g.java, g.unseen = nil, map[int]nature{}, false, true
	for _, pid := range applicationPids() {
		if p, err := open(pid); err == nil {
			p.until = start.Add(aheadBudget)
			targets, _, _, _, _ := g.find(p)
			g.held, g.busy[pid] = append(g.held, targets...), p.nature
			p.mem.Close()
		}
	}
	ahead, found := ms(start), g.byProcess()
	for looks := 1; ; looks++ {
		g.report = report{State: "held", AheadMs: ahead, Looks: looks}
		mark, err := lastKernelMessage()
		if err != nil {
			g.refuse("the kernel log cannot be read: %v", err)
		}
		g.mark, g.since = mark, time.Now()
		pids, err := freeze(deadline)
		g.report.HeldAt, g.report.FreezeMs, g.report.Processes = time.Now().UnixMilli(), ms(g.since), len(pids)
		if err != nil {
			g.refuse("the application cannot be frozen: %v", err)
			return
		}
		again := false
		for _, pid := range pids {
			if p, err := open(pid); err == nil {
				p.nature = g.busy[pid] // of one that is new nothing is known yet
				again = p.inUse(found[pid]) != "" || p.making != "" || again
				p.mem.Close()
			}
		}
		if !again || time.Now().After(last) || thaw() != nil {
			return
		}
		time.Sleep(soon)
	}
}

// lookInCopy looks through all of the memory in a copy, where the application is
// as it was when it was held. There is no other moment to wait for any more.
func (g *guard) lookInCopy() {
	was, mark := g.report, g.mark
	g.look(time.Now().Add(hookBudget))
	g.mark, g.unseen = mark, false
	g.report.Copy, g.report.Looks = was.Copy, was.Looks
	g.report.AheadMs, g.report.HeldAt, g.report.FreezeMs, g.report.ReseedMs = was.AheadMs, was.HeldAt, was.FreezeMs, was.ReseedMs
}

// byProcess is all that was found, by process.
func (g *guard) byProcess() map[int][]target {
	all := map[int][]target{}
	for _, t := range g.held {
		all[t.pid] = append(all[t.pid], t)
	}
	return all
}

// find is what the agent knows of one process, and every generator in it.
func (g *guard) find(p *process) (targets []target, knows map[string]bool, sure bool, read uint64, err error) {
	knows, sure = g.judge(p)
	targets, read, err = p.scan()
	p.javaSeeds(targets)
	for _, k := range p.keeps {
		if t, sure := p.kept(k); t != nil {
			targets = append(targets, *t)
		} else if !sure {
			g.warn("process %d (%s): the agent did not find what %s keeps", p.pid, filepath.Base(p.exe), k.kind)
		}
	}
	for _, c := range p.cLibraries {
		random, sure := p.cRandom(c)
		targets = append(targets, random...)
		if !sure {
			g.warn("process %d (%s): the agent did not find what random() of its C library keeps", p.pid, filepath.Base(p.exe))
		}
	}
	return
}

// look freezes the application and finds its generators. It answers how long to
// let it go on when it came at a bad moment, and another would do.
func (g *guard) look(deadline time.Time) (wait time.Duration) {
	g.report = report{State: "held", Found: map[string]int{}}
	g.held, g.busy, g.java = nil, map[int]nature{}, false
	mark, err := lastKernelMessage()
	if err != nil {
		g.refuse("the kernel log cannot be read: %v", err)
	}
	g.mark = mark
	start := time.Now()
	pids, err := freeze(deadline)
	g.since, g.report.HeldAt = start, time.Now().UnixMilli()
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
		targets, knows, sure, read, err := g.find(p)
		g.java = g.java || p.java != nil
		use := p.inUse(targets)
		if len(targets)+len(p.keys)+len(p.unnamed)+len(p.mixers) > 0 || p.java != nil {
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
	return slices.Contains([]string{kindV8, kindPython, kindMySQL, kindPostgres, kindC}, kind) && slices.Contains(g.config.Keep, kind)
}

// afterFork runs in the copy: nothing of the application has run yet.
func (g *guard) afterFork() {
	g.mu.Lock()
	defer g.mu.Unlock()
	defer g.settle()
	held := g.waits() || g.report.State == "refused"
	g.forked, g.report.Copy = true, true
	if !held || !frozen() {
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
	if g.unseen {
		g.lookInCopy()
	}
	if g.report.State == "refused" {
		return
	}
	g.repairHeld()
	g.outlastJava()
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

// javaKeeps is for how long Java's SecureRandom gives out bytes that it has ready,
// by the clock that tells the time. Then it takes new ones from the kernel.
const javaKeeps = 100

// outlastJava waits until all that Java has ready is too old for it.
func (g *guard) outlastJava() {
	for start := time.Now(); g.java && time.Now().UnixMilli() < g.report.HeldAt+javaKeeps; time.Sleep(time.Millisecond) {
		if time.Since(start) > time.Second {
			g.refuse("the clock is behind that of the machine this was copied from, and until it is not Java's SecureRandom may give out what that one does")
			return
		}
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
		p.nature = g.busy[pid]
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
	if g.waits() {
		thaw()
		g.report.State, g.report.Because = "released", "the machine woke"
	}
	g.settle() // a copy that must not run is no better for having slept
}

// letGo waits until the snapshot is taken, and lets the machine that was captured
// go on. virtax stops the processors, saves what they had, sets the memory and the
// disks apart, and only then counts on and lets them run again. In a copy the count
// stays as it was, and the id is another.
func (g *guard) letGo(hold int, was sign) {
	because := "nothing said that the snapshot is taken"
	for start := time.Now(); ; time.Sleep(soon) {
		now := signNow()
		if !bytes.Equal(now.ID, was.ID) {
			g.untold(hold)
			return
		}
		if was.Counts && now.Counts && now.Resumes != was.Resumes {
			because = "the snapshot is taken"
			break
		}
		if time.Since(start) > unattended {
			break
		}
	}
	g.release(hold, because)
}

// untold gives up a machine that became another while it was held, if virtax does
// not tell the agent how: a copy looks the same in it as one that moved.
func (g *guard) untold(hold int) {
	time.Sleep(2 * unattended)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.holds == hold && g.waits() {
		g.forked, g.report.Copy = true, true
		g.refuse("this machine was copied or moved while it was held, and virtax did not tell the agent which")
		g.settle()
	}
}

// release does nothing in a copy: only the hook that repairs it lets it go.
func (g *guard) release(hold int, because string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.holds != hold || !g.waits() || g.carried() {
		return
	}
	if err := thaw(); err != nil {
		g.warn("thaw: %v", err)
	}
	g.report.State, g.report.Because = "released", because
	if !g.since.IsZero() {
		g.report.HeldMs = ms(g.since)
	}
	g.save()
}

// safely does what may meet memory that nobody thought of. When it fails, that
// must not pass for a success.
func (g *guard) safely(do func()) {
	defer func() {
		if failed := recover(); failed != nil {
			log.Printf("panic: %v\n%s", failed, debug.Stack())
			g.mu.Lock()
			defer g.mu.Unlock()
			g.refuse("the agent failed: %v", failed)
			if g.forked {
				g.settle()
			} else {
				g.save()
			}
		}
	}()
	do()
}
