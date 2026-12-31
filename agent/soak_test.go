package main

import (
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

var soak = flag.Duration("soak", 0, "stop, scan, repair and let go the programs in other containers for so long")

var without = flag.String("without", "", "kinds that are found, but not repaired")

// makesKey asks what a program said last whether it makes RSA keys, and one now.
func makesKey(pid int) (makes, now bool) {
	f, err := os.Open(fmt.Sprintf("/proc/%d/root/tmp/ticks", pid))
	if err != nil {
		return
	}
	defer f.Close()
	f.Seek(-2000, io.SeekEnd)
	b, _ := io.ReadAll(f)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.Contains(string(b), ".rsaKey "), strings.Contains(lines[len(lines)-1], ".begins ")
}

// TestSoak does to real programs, without any copy, all that the agent does to
// one in a copy, many times. It must find the same each time, they must not
// notice, and no generator may go on from what it had before.
func TestSoak(t *testing.T) {
	if *soak == 0 {
		t.Skip("needs programs in other containers")
	}
	g := &guard{libraries: map[string]library{}}
	g.learnMakers() // as the agent does before anyone takes a snapshot
	numbers := regexp.MustCompile(`process \d+|at [0-9a-f]+|go-rand:\d+`)
	told := map[string]bool{}
	seen, rounds, refused, looks, live, lost, held, amid, refilled := map[string]int{}, 0, 0, 0, 0, 0, 0, 0, 0
	var freeze, scan, repair, longest float64
	type place struct {
		pid  int
		kind string
		at   uint64
	}
	before, given := map[place][2]uint64{}, map[place][2]uint64{}
	// each calls visit with what a generator's next values come from: the state of
	// Math.random, or the first bytes of a cache of Node's that is not used up.
	// Some say that none of it is used before they fill it: then filling is where it is.
	each := func(visit func(of place, from [2]uint64, filling uint64)) {
		for pid, targets := range g.byProcess() {
			p, err := open(pid)
			if err != nil {
				t.Fatal(err)
			}
			for _, target := range targets {
				from, filling := target.state, uint64(0)
				if target.kind != kindV8 {
					used, err := p.words(target.at, 1)
					if len(target.bytes) == 0 || err != nil || used[0] == target.spent {
						continue
					}
					from = target.bytes[0].from
					if target.live && used[0] == 0 {
						filling = from
					}
				}
				if w, err := p.words(from, 2); err == nil {
					visit(place{pid, target.kind, target.at}, [2]uint64{w[0], w[1]}, filling)
				}
			}
			p.mem.Close()
		}
	}
	for end := time.Now().Add(*soak); time.Now().Before(end); rounds++ {
		start := time.Now()
		var rust []running
		var java []javaRing
		var tables, numpy, ofBun []target
		var plays []playing
		var refills []newBytes
		g.hold(start.Add(hookBudget))
		if g.report.State == "held" {
			for pid := range g.busy {
				if makes, now := makesKey(pid); makes {
					held++
					if now {
						amid++
					}
				}
			}
			tests := 0 // each may take 50 ms
			each(func(of place, now [2]uint64, filling uint64) {
				old, known := before[of]
				switch {
				case !known:
				case of.kind != kindV8:
					if now == old && filling != 0 {
						refills = append(refills, newBytes{of.pid, of.at, filling, old})
					} else if now == old {
						lost++
					}
				case now != given[of] && tests < 4:
					tests++
					if !comes(now, given[of]) && comes(now, old) {
						lost++
					}
				}
			})
			clear(before)
			each(func(of place, now [2]uint64, _ uint64) { before[of] = now })
			for _, target := range g.held {
				if target.live && target.kind == kindInt {
					live++
				}
			}
			var missing int
			java = javaRunning(g.byProcess())
			if rust, missing = rustRunning(g.byProcess()); missing > 0 {
				fmt.Printf("SOAK %d generators of Rust's or Go's were not found\n", missing)
				lost += missing
			}
			for _, target := range g.held {
				switch target.kind {
				case kindTwister:
					if about := fmt.Sprintf("%d at %x", target.pid, target.at); !told[about] {
						told[about] = true
						exe, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", target.pid))
						w := words(target.old)
						fmt.Printf("SOAK a twister: round %d, %s in %s, room %d, made %v, seeded %v, begins %x\n", rounds, about, exe, target.twister.room, target.twister.made(w, target.twister.n-1), target.twister.seeded(w), w[:4])
					}
					tables = append(tables, target)
				case kindNumpy:
					numpy = append(numpy, target)
				case kindBoring, kindStore, kindRC4:
					ofBun = append(ofBun, target)
				}
			}
			plays = playsWere(g.byProcess())
			g.held = slices.DeleteFunc(g.held, func(t target) bool { return *without == "all" || slices.Contains(strings.Split(*without, ","), t.kind) })
			g.held = slices.DeleteFunc(g.held, func(t target) bool { // the program itself must do it
				return slices.ContainsFunc(refills, func(r newBytes) bool { return r.pid == t.pid && r.count == t.at })
			})
			g.repairHeld()
			each(func(of place, now [2]uint64, _ uint64) { given[of] = now })
		}
		if err := thaw(); err != nil {
			t.Fatal(err)
		}
		for _, r := range refills {
			refilled++
			if !r.comes() {
				lost++
			}
		}
		for _, r := range rust {
			lost += r.lost()
		}
		lost += playsLost(plays) + twistersLost(tables) + numpyLost(numpy)
		if len(ofBun) > 0 {
			lost += bunLost(ofBun)
		}
		for _, r := range java {
			lost += r.lost()
		}
		r := g.report
		if r.State == "refused" {
			refused++
		}
		looks += r.Looks
		freeze, scan, repair, longest = freeze+r.FreezeMs, scan+r.ScanMs, repair+r.RepairMs, max(longest, ms(start))
		seen[numbers.ReplaceAllStringFunc(fmt.Sprint(r.State, " found ", r.Found, " repaired ", r.Repaired, " refusals ", r.Refusals, " warnings ", r.Warnings, " notes ", r.Notes, " ", r.Libraries), func(s string) string {
			if strings.HasPrefix(s, "go-rand:") { // threads that have ended leave theirs behind
				return "go-rand:~"
			}
			return "~"
		})]++
		time.Sleep(time.Duration(rand.IntN(40)) * time.Millisecond)
	}
	n := float64(rounds)
	if held > 0 {
		fmt.Printf("SOAK it was held %d times, %d of them while a key was being made\n", held, amid)
	}
	fmt.Printf("SOAK %d rounds, %d refused, %d repairs lost, %d under a thread in the module, %.1f looks each; on average freeze %.1f ms, scan %.1f ms, repair %.1f ms; longest %.1f ms\n", rounds, refused, lost, live, float64(looks)/n, freeze/n, scan/n, repair/n, longest)
	if refilled > 0 {
		fmt.Printf("SOAK %d times a library had said that none of its bytes is used, and was about to make them\n", refilled)
	}
	for what, times := range seen {
		fmt.Printf("SOAK %5d x %s\n", times, what)
	}
	if refused+lost > 0 || amid*10 > held { // another thread takes a moment to begin with a key, and to say that it is made
		t.Fail()
	}
}

// newBytes are on their way to a cache that says none of it is used, and still has the old ones.
type newBytes struct {
	pid         int
	count, from uint64
	old         [2]uint64
}

// comes is whether the program, let go on, takes new bytes before it uses any.
func (r newBytes) comes() bool {
	p, err := open(r.pid)
	if err != nil {
		return false
	}
	defer p.mem.Close()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Microsecond) {
		used, err := p.words(r.count, 1) // before the bytes: it counts on only after they are there
		if err != nil {
			return false
		}
		if now, err := p.words(r.from, 2); err != nil || [2]uint64{now[0], now[1]} != r.old {
			return err == nil
		}
		if used[0] != 0 {
			return false
		}
	}
	return false
}
