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
// one in a copy, many times. It must find the same each time, and they must not
// notice.
func TestSoak(t *testing.T) {
	if *soak == 0 {
		t.Skip("needs programs in other containers")
	}
	g := &guard{libraries: map[string][]maker{}}
	numbers := regexp.MustCompile(`process \d+|at [0-9a-f]+|: \d+ threads`)
	seen, rounds, refused := map[string]int{}, 0, 0
	var freeze, scan, repair, longest float64
	for end := time.Now().Add(*soak); time.Now().Before(end); rounds++ {
		g.hold(time.Now().Add(hookBudget))
		if g.report.State == "held" {
			g.repairHeld()
		}
		if err := thaw(); err != nil {
			t.Fatal(err)
		}
		r := g.report
		if r.State == "refused" {
			refused++
		}
		freeze, scan, repair, longest = freeze+r.FreezeMs, scan+r.ScanMs, repair+r.RepairMs, max(longest, r.FreezeMs+r.ScanMs+r.RepairMs)
		seen[numbers.ReplaceAllString(fmt.Sprint(r.State, " found ", r.Found, " repaired ", r.Repaired, " refusals ", r.Refusals, " warnings ", r.Warnings, " notes ", r.Notes, " ", r.Libraries), "~")]++
		time.Sleep(time.Duration(rand.IntN(40)) * time.Millisecond)
	}
	n := float64(rounds)
	fmt.Printf("SOAK %d rounds, %d refused; on average freeze %.1f ms, scan %.1f ms, repair %.1f ms; longest %.1f ms\n", rounds, refused, freeze/n, scan/n, repair/n, longest)
	for what, times := range seen {
		fmt.Printf("SOAK %5d x %s\n", times, what)
	}
	if refused > 0 {
		t.Fail()
	}
}
