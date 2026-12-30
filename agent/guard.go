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
	"strings"
	"sync"
	"time"
)

const (
	hookBudget   = 4 * time.Second // init waits 5 s for a hook, then the snapshot is taken without its answer
	freezeBudget = 500 * time.Millisecond
	reseedBudget = 3 * time.Second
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
	// Whether each copy gets a machine-id and SSH host keys of its own.
	Identity bool `json:"identity"`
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
	HeldAt    int64          `json:"heldAt,omitempty"` // when it was stopped for the snapshot, in ms since 1970
	HeldMs    float64        `json:"heldMs,omitempty"` // and for how long, in the machine that was captured
	FreezeMs  float64        `json:"freezeMs"`
	ScanMs    float64        `json:"scanMs"`
	ReseedMs  float64        `json:"reseedMs"`
	RepairMs  float64        `json:"repairMs"`
	// What of the machine's identity was made anew in this copy, and how long it took.
	Identity   map[string]int `json:"identity,omitempty"`
	IdentityMs float64        `json:"identityMs,omitempty"`
}

type guard struct {
	mu     sync.Mutex
	report report
	mark   uint64    // the kernel log's last message before the snapshot
	sign   sign      // and what virtax told
	holds  int       // how many times it was held
	since  time.Time // when it was stopped
	held   []target
	busy   map[int]nature // by pid, of those where a thread may be at a bad moment
	java   bool           // there is one
	forked bool           // this memory was copied since it was held

	configMu sync.Mutex
	config   config
	given    bool // since the agent began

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

// configure answers at once, also while the agent looks through the memory. virtax
// configures the agent anew in each copy, and unless that has an answer within five
// seconds it does not tell the agent at all that this is a copy.
func (g *guard) configure(raw []byte) {
	var c config
	if len(raw) > 0 && json.Unmarshal(raw, &c) != nil {
		return
	}
	g.configMu.Lock()
	g.config, g.given = c, true
	g.configMu.Unlock()
	go func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.save()
	}()
}

func (g *guard) settings() config {
	g.configMu.Lock()
	defer g.configMu.Unlock()
	return g.config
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
	g.forked, g.sign, g.report = false, signNow(), report{State: "held"}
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
	for looks := 1; ; looks++ {
		wait := g.look(deadline, looks)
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
// let it go on when it came at a bad moment, and another would do. It is told how many
// looks this is.
func (g *guard) look(deadline time.Time, looks int) (wait time.Duration) {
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
		knows, sure := g.judge(p)
		g.java = g.java || p.java != nil
		targets, read, err := p.scan()
		p.javaSeeds(targets)
		for _, k := range p.keeps {
			if t, sure := p.kept(k); t != nil {
				targets = append(targets, *t)
			} else if !sure {
				g.warn("process %d (%s): the agent did not find what %s keeps", pid, filepath.Base(p.exe), k.kind)
			}
		}
		for _, c := range p.cLibraries {
			random, sure := p.cRandom(c)
			targets = append(targets, random...)
			if !sure {
				g.warn("process %d (%s): the agent did not find what random() of its C library keeps", pid, filepath.Base(p.exe))
			}
		}
		use := p.inUse(targets)
		if len(targets)+len(p.keys)+len(p.unnamed)+len(p.mixers)+len(p.golang) > 0 || p.java != nil || p.boring {
			g.busy[pid] = p.nature
		}
		halfway := p.chacha || p.refilling
		if halfway && p.abandoned(looks) {
			g.note("process %d has what is left of a generator that nobody goes on with", pid)
			halfway = false
		}
		switch {
		case use != "":
		case halfway && p.chacha:
			use = "SQLite was making random bytes"
		case halfway || p.golangLacks(count(targets)[kindGo]):
			use = "a generator was making its next numbers"
		}
		if p.encrypts && p.bun {
			p.making = "Bun's BoringSSL was making random bytes"
		} else if p.encrypts {
			use = "a BoringSSL was making random bytes"
		}
		if len(p.twisted) > 0 && count(targets)[kindTwister] == 0 {
			g.warn("process %d (%s): the agent did not find the Mersenne Twister of %s, if there is one yet", pid, filepath.Base(p.exe), strings.Join(p.twisted, ", "))
		}
		if n := count(targets); n[kindStore] > n[kindBoring] && p.making == "" { // each was filled from one
			p.making = "the agent found fewer generators of Bun's BoringSSL than there must be"
		}
		if n := p.playing.Load(); n > mostPlays {
			g.warn("process %d (%s): of %d generators of Java's not all are repaired", pid, filepath.Base(p.exe), n)
		}
		if p.doubted.Load() {
			g.warn("process %d (%s): the state of one of Java's Random could be something else by now, and is not repaired", pid, filepath.Base(p.exe))
		}
		if p.otherNumpy {
			g.warn("process %d (%s): numpy's Philox or SFC64 is not repaired", pid, filepath.Base(p.exe))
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
		if p.boring && has[kindBoring] == 0 && !p.encrypts {
			g.note("process %d has not used its BoringSSL's generator", pid)
		}
	}
	g.report.ScanMs = ms(start)
	if time.Now().After(deadline) {
		g.note("its memory took longer to look through than virtax waits")
	}
	if g.settings().Strict && len(g.report.Warnings) > 0 {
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
	return slices.Contains([]string{kindV8, kindPython, kindMySQL, kindPostgres, kindC, kindTwister, kindGoSource, kindNumpy, kindJavaRandom, kindPHP}, kind) && slices.Contains(g.settings().Keep, kind)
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
	g.repairHeld()
	g.outlastJava()
	if g.report.State == "refused" || !g.becomeAnother() {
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
