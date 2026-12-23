package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"regexp"
	"testing"
	"time"
)

var soak = flag.Duration("soak", 0, "stop, scan, repair and let go the programs in other containers for so long")

// TestSoak does to real programs, without any copy, all that the agent does to
// one in a copy, many times. It must find the same each time, they must not
// notice, and no generator may go on from what it had before.
func TestSoak(t *testing.T) {
	if *soak == 0 {
		t.Skip("needs programs in other containers")
	}
	g := &guard{libraries: map[string]library{}}
	numbers := regexp.MustCompile(`process \d+|at [0-9a-f]+`)
	seen, rounds, refused, looks, live, lost := map[string]int{}, 0, 0, 0, 0, 0
	var freeze, scan, repair, longest float64
	type place struct {
		pid  int
		kind string
		at   uint64
	}
	before, given := map[place][2]uint64{}, map[place][2]uint64{}
	// each calls visit with what a generator's next values come from: the state of
	// Math.random, or the first bytes of a cache of Node's that is not used up.
	each := func(visit func(of place, from [2]uint64)) {
		for pid, targets := range g.byProcess() {
			p, err := open(pid)
			if err != nil {
				t.Fatal(err)
			}
			for _, target := range targets {
				from := target.state
				if target.kind != kindV8 {
					used, err := p.words(target.at, 1)
					if len(target.bytes) == 0 || err != nil || used[0] == target.spent {
						continue
					}
					from = target.bytes[0].from
				}
				if w, err := p.words(from, 2); err == nil {
					visit(place{pid, target.kind, target.at}, [2]uint64{w[0], w[1]})
				}
			}
			p.mem.Close()
		}
	}
	for end := time.Now().Add(*soak); time.Now().Before(end); rounds++ {
		start := time.Now()
		g.hold(start.Add(hookBudget))
		if g.report.State == "held" {
			tests := 0 // each may take 50 ms
			each(func(of place, now [2]uint64) {
				old, known := before[of]
				switch {
				case !known:
				case of.kind != kindV8:
					if now == old {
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
			each(func(of place, now [2]uint64) { before[of] = now })
			for _, target := range g.held {
				if target.live && target.kind == kindInt {
					live++
				}
			}
			g.repairHeld()
			each(func(of place, now [2]uint64) { given[of] = now })
		}
		if err := thaw(); err != nil {
			t.Fatal(err)
		}
		r := g.report
		if r.State == "refused" {
			refused++
		}
		looks += r.Looks
		freeze, scan, repair, longest = freeze+r.FreezeMs, scan+r.ScanMs, repair+r.RepairMs, max(longest, ms(start))
		seen[numbers.ReplaceAllString(fmt.Sprint(r.State, " found ", r.Found, " repaired ", r.Repaired, " refusals ", r.Refusals, " warnings ", r.Warnings, " notes ", r.Notes, " ", r.Libraries), "~")]++
		time.Sleep(time.Duration(rand.IntN(40)) * time.Millisecond)
	}
	n := float64(rounds)
	fmt.Printf("SOAK %d rounds, %d refused, %d repairs lost, %d under a thread in the module, %.1f looks each; on average freeze %.1f ms, scan %.1f ms, repair %.1f ms; longest %.1f ms\n", rounds, refused, lost, live, float64(looks)/n, freeze/n, scan/n, repair/n, longest)
	for what, times := range seen {
		fmt.Printf("SOAK %5d x %s\n", times, what)
	}
	if refused+lost > 0 {
		t.Fail()
	}
}
