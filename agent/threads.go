package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// A thread is stopped anywhere, also after it read how much of a cache is used
// and before it wrote that it used more. What the agent writes there is then
// lost, or counted on from. So it looks where every thread is.

// thread is where one was stopped.
type thread struct {
	sp, pc    uint64
	computing bool // in no system call, or in one that is over at once
	running   bool // in none
	id        int
}

var (
	// The system calls that wait for events. Whoever is in one of them is in the
	// middle of nothing.
	waits = map[string][]string{"amd64": {"232", "281", "441"}, "arm64": {"22", "441"}}[runtime.GOARCH]
	// Those that wait for nobody, and that whoever computes makes in between: for
	// random bytes, which OpenSSL also asks its process id for, for memory, and for
	// the time. One in a hundred looks at a thread that makes a key finds it there.
	brief = map[string][]string{ // getrandom, getpid, gettid, brk, mmap, mprotect, munmap, mremap, madvise, sched_yield, clock_gettime
		"amd64": {"318", "39", "186", "12", "9", "10", "11", "25", "28", "24", "228"},
		"arm64": {"278", "172", "178", "214", "222", "226", "215", "216", "233", "124", "113"},
	}[runtime.GOARCH]
)

// threads are those that may be in the middle of something. It answers also
// whether every one said where it is.
func (p *process) threads() (all []thread, sure bool) {
	files, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/syscall", p.pid))
	sure = len(files) > 0
	for _, file := range files {
		// The system call's number and arguments, or -1, then the stack pointer and
		// where it goes on.
		b, err := os.ReadFile(file)
		f := strings.Fields(string(b))
		if err != nil || len(f) < 3 {
			sure = false
			continue
		}
		if slices.Contains(waits, f[0]) {
			continue
		}
		sp, _ := strconv.ParseUint(f[len(f)-2], 0, 64)
		pc, _ := strconv.ParseUint(f[len(f)-1], 0, 64)
		id, _ := strconv.Atoi(filepath.Base(filepath.Dir(file)))
		all = append(all, thread{sp, pc, f[0] == "-1" || slices.Contains(brief, f[0]), f[0] == "-1", id})
	}
	return
}

// stands is what is on a thread's stack, and the places in code from which it and
// the functions that called each other go on. Node, as its V8, keeps frame
// pointers: a frame begins with where its caller's begins, and the place to
// return to is next. What calls that have returned left there looks the same.
// So the lowest frame, and those before its caller's, may be in use or not. From
// its caller's on each is.
func (p *process) stands(t thread) (stack, places []uint64) {
	places = []uint64{t.pc}
	in, ok := p.writable.of(t.sp)
	if !ok || t.sp%8 != 0 {
		return
	}
	isCode := func(w uint64) bool { return p.code.has(w) || p.made.has(w) }
	stack, _ = p.words(t.sp, int(min(in.to-t.sp, 64<<10)/8))
	n := len(stack)
	caller := func(i int) int { return int(min((stack[i]-t.sp)/8, uint64(n))) }
	// How many frames there are from each word on, if one begins there, and where
	// the last is. The most lead to where the thread began.
	frames, last, most := make([]int, n+1), make([]int, n+1), n
	for i := n - 2; i >= 0 && p.node; i-- {
		if w := stack[i]; w%8 != 0 || w <= t.sp+uint64(i)*8 || w >= in.to || !isCode(stack[i+1]) {
			continue
		}
		if frames[i], last[i] = frames[caller(i)]+1, last[caller(i)]; frames[i] == 1 {
			last[i] = i
		}
		if frames[i] > frames[most] {
			most = i
		}
	}
	leads := func(i int) bool { return frames[i] > 0 && last[i] == last[most] }
	lowest := 0
	for lowest < n && !leads(lowest) {
		lowest++
	}
	for _, w := range stack[:min(lowest, 256)] { // a function that has no frame, or none yet
		if isCode(w) {
			places = append(places, w)
		}
	}
	if lowest == n {
		return
	}
	for i := lowest; i < caller(lowest); i++ {
		if leads(i) {
			places = append(places, stack[i+1])
		}
	}
	for i := caller(lowest); frames[i] > 0; i = caller(i) {
		places = append(places, stack[i+1])
	}
	return
}

// inUse answers what a thread was in the middle of making when it was stopped, so
// that another moment is better, or sets p.making when nothing else will do. And
// it marks the caches of Node's that a thread may be using.
func (p *process) inUse(found []target) string {
	if len(found)+len(p.keys)+len(p.unnamed)+len(p.mixers)+len(p.golang) == 0 && p.java == nil && !p.boring {
		return ""
	}
	threads, sure := p.threads()
	if !sure {
		return "a thread did not say where it was"
	}
	return p.uses(threads, found)
}

// abandoned is whether a generator that is in the middle of its next numbers will stay
// so, for no thread computes anything, and it was let go on a few times. Go leaves such
// things behind when it gives a goroutine a larger stack while that makes them there.
func (p *process) abandoned(looks int) bool { return p.idle && looks >= 5 }

func (p *process) uses(threads []thread, found []target) (use string) {
	p.idle = !slices.ContainsFunc(threads, func(t thread) bool { return t.computing })
	named := map[uint64]bool{} // the contexts of Node's crypto modules, and which a thread may be using
	for _, t := range found {
		if t.context != 0 && !t.ended {
			named[t.context] = false
		}
	}
	name := func(w uint64) {
		if _, is := named[w]; is {
			named[w] = true
		}
	}
	pages := map[span]bool{}
	var stacks [][]uint64
	for _, thread := range threads {
		if p.bun && thread.computing {
			p.making = "Bun was at work, maybe on a key,"
		}
		stack, places := p.stands(thread)
		stacks = append(stacks, stack)
		for _, w := range append(stack, thread.pc) {
			name(w)
			if made, ok := p.made.of(w); ok {
				from := w &^ (v8Page - 1)
				pages[span{max(from, made.from), min(from+v8Page, made.to)}] = true
			}
		}
		switch {
		case !thread.computing:
		case slices.ContainsFunc(places, p.keys.has) || !p.node && slices.ContainsFunc(stack, p.keys.has):
			// Copies would go on from the same half: RSA keys that have one of their two
			// primes in common give both away. What multiplies has kilobytes of numbers on
			// the stack, and without frames nothing tells which words are places. So there
			// any may be one: to wait once too often is better than to miss one.
			p.making = "a key was being made"
		case slices.ContainsFunc(places, p.unnamed.has):
			use = "an OpenSSL or a BoringSSL was at work, maybe on a key,"
		case slices.ContainsFunc(places, p.mixers.has):
			use = "random numbers of Rust's were being made"
		}
		// It calls nothing, so the stack has a place in it only when a signal came.
		if p.golang.has(thread.pc) || slices.ContainsFunc(stack, p.golang.has) {
			use = "random numbers of Go's were being made"
		}
		if p.pcg.has(thread.pc) {
			use = "random numbers of numpy's were being made"
		}
		for _, t := range found {
			switch {
			case !thread.computing:
			case t.code != span{} && slices.ContainsFunc(places, t.code.has):
				use = "random bytes were being made"
			case p.reseeds(t, stack):
				use = "a generator of Rust's was about to take a new key"
			case t.kind == kindV8 && p.refills(t, stack):
				use = "Math.random was about to make its next numbers"
			}
		}
	}
	// What V8 made of a function may have others in it, and then has their context
	// somewhere on its page, at any byte.
	for page := range pages {
		code, _ := p.read(page.from, int(page.to-page.from))
		for i := range len(code) - 7 {
			if w := binary.LittleEndian.Uint64(code[i:]); w>>48 == 0 && isTagged(w) {
				name(w)
			}
		}
	}
	if p.java != nil && p.moves() {
		use = "Java was moving its objects"
	}
	if !p.javaHolds(threads, stacks, append(slices.Clip(found), p.stateless...)) {
		use = "a thread did not say what it had in hand"
	} else if p.java != nil && p.javaSeeded(threads, stacks) {
		use = "a generator of Java's was about to get its first seed"
	}
	if used, sure := p.playsUsed(threads, stacks, found); !sure {
		use = "a thread did not say what it had in hand"
	} else if used {
		use = "random numbers of Java's were being made"
	}
	if used, sure := p.mathInHand(threads, stacks, found); !sure {
		use = "a thread did not say what it had in hand"
	} else if used {
		use = "Math.random was making its next numbers"
	}
	for i, t := range found {
		// Bytes that are on their way count from the first on as soon as they are there.
		filling := !t.ended && p.isTrue(t.filling)
		found[i].live = named[t.context] || filling
		if t.java.object != 0 && p.javaUses(t, threads, stacks) {
			found[i].live, use = true, "random bytes of Java's were being made"
		}
		if t.kind == kindNanoid && found[i].live {
			use = "nanoid was making ids"
		}
		if t.kind == kindSocketIO { // an object may be in a register only
			found[i].live = !t.ended && !p.idle
			if filling { // to where nobody can see them yet
				use = "random bytes for socket.io's sessions were on their way"
			}
		}
		if _, making := p.provesV8(t); t.kind == kindV8 && making {
			use = "Math.random was making its next numbers"
		}
	}
	return
}

// refills is whether Math.random is near the top of a stack and has no number
// left. It has the state in hand then, before it changes anything. V8 keeps the
// function and its context one after the other in a frame.
func (p *process) refills(t target, stack []uint64) bool {
	left, err := p.words(t.left, 1)
	if err != nil || left[0] != 0 {
		return false
	}
	for i := range min(len(stack), 128) - 1 {
		if p.holds(stack[i+1], t.left) && p.isNamed(stack[i], "random") {
			return true
		}
	}
	return false
}

// holds is whether a word points to a context that has this variable.
func (p *process) holds(context, variable uint64) bool {
	if !isTagged(context) {
		return false
	}
	w, err := p.words(context-1, 2)
	return err == nil && isSmi(w[1], 4096) && context+15 <= variable && variable < context+15+w[1]>>32*8
}

// isNamed is whether a word points to a function of V8's own with this name. The
// function has a description, and that the name, each at another place in other
// versions.
func (p *process) isNamed(function uint64, name string) bool {
	if !isTagged(function) {
		return false
	}
	parts, _ := p.words(function-1, 8)
	for _, part := range parts[1:] {
		if !isTagged(part) {
			continue
		}
		about, _ := p.words(part-1, 6)
		if slices.ContainsFunc(about[1:], func(w uint64) bool { return isTagged(w) && p.text(w-1) == name }) {
			return true
		}
	}
	return false
}
