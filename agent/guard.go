package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	hookBudget   = 4 * time.Second // init waits 5 s for a hook, then goes on without its answer
	reseedBudget = 3 * time.Second
	// A machine that was captured without the host tool is let go after this:
	// long after the snapshot, which virtax takes as soon as the hook answers.
	unattended = 15 * time.Second
)

type config struct {
	Strict bool     `json:"strict"` // refuse where the agent would only warn
	Keep   []string `json:"keep"`   // "v8-math", "python-random": left as they were copied
}

// report is what the agent did, for the host and for people.
type report struct {
	State     string         `json:"state"` // idle, held, released, protected, refused
	Copy      bool           `json:"copy"`
	Because   string         `json:"because,omitempty"` // why it was released
	Refusals  []string       `json:"refusals,omitempty"`
	Warnings  []string       `json:"warnings,omitempty"`
	Found     map[string]int `json:"found,omitempty"`
	Repaired  map[string]int `json:"repaired,omitempty"`
	Kept      map[string]int `json:"kept,omitempty"`
	Libraries []string       `json:"libraries,omitempty"`
	Processes int            `json:"processes"`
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
	forked bool // this memory was copied since it was held

	libraryMu sync.Mutex
	libraries map[string]string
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

// beforeCapture freezes the application and, while it is still, finds every
// generator. A fork has the same addresses, so it need not look again.
func (g *guard) beforeCapture() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.forked && g.report.State == "refused" {
		return // a copy of an unsafe copy is no safer
	}
	deadline := time.Now().Add(hookBudget)
	g.report = report{State: "held", Found: map[string]int{}}
	g.held, g.forked, g.id = nil, false, generation()
	g.holds++
	go g.releaseUnattended(g.holds)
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
		return
	}
	start = time.Now()
	for _, pid := range pids {
		p, err := open(pid)
		if err != nil {
			g.refuse("process %d cannot be read: %v", pid, err)
			continue
		}
		supported := g.judgeLibraries(p)
		targets, read, err := p.scan(deadline)
		p.mem.Close()
		if err != nil {
			g.refuse("process %d was not read whole: %v", pid, err)
		}
		for _, doubt := range p.doubts {
			g.refuse("process %d: %v", pid, doubt)
		}
		g.report.ScannedMB += int(read >> 20)
		g.held = append(g.held, targets...)
		openssl, script, crypto := 0, false, false
		for _, t := range targets {
			g.report.Found[t.kind]++
			switch t.kind {
			case kindOpenSSL:
				openssl++
			case kindV8:
				script = true
			case kindInt:
				crypto = true
			}
		}
		if openssl > 0 && !crypto && (script || filepath.Base(p.exe) == "node") {
			g.warn("process %d is Node, and its crypto module was not found", pid)
		}
		if len(targets) == 0 && !supported {
			g.warn("process %d (%s) has nothing the agent knows", pid, filepath.Base(p.exe))
		}
		if supported && openssl == 0 {
			g.warn("process %d has OpenSSL but no generator in use yet", pid)
		}
	}
	g.report.ScanMs = ms(start)
	if g.config.Strict && len(g.report.Warnings) > 0 {
		g.refuse("strict: %d warnings", len(g.report.Warnings))
	}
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
	start = time.Now()
	g.report.Repaired, g.report.Kept = map[string]int{}, map[string]int{}
	byProcess := map[int][]target{}
	for _, t := range g.held {
		if slices.Contains(g.config.Keep, t.kind) && (t.kind == kindV8 || t.kind == kindPython) {
			g.report.Kept[t.kind]++
			continue
		}
		byProcess[t.pid] = append(byProcess[t.pid], t)
	}
	for pid, targets := range byProcess {
		p, err := open(pid)
		if err != nil {
			g.refuse("process %d cannot be written: %v", pid, err)
			continue
		}
		for _, t := range targets {
			if err := p.repair(t); err != nil {
				g.refuse("process %d, %s at %x: %v", pid, t.kind, t.at, err)
				continue
			}
			g.report.Repaired[t.kind]++
		}
		p.mem.Close()
	}
	g.report.RepairMs = ms(start)
	if g.report.State == "refused" {
		return
	}
	if err := thaw(); err != nil {
		g.refuse("the application cannot be thawed: %v", err)
		return
	}
	g.report.State = "protected"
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
