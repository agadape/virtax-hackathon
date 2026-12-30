// Takes values from Go's generators. It keeps each busy in a thread of its own, which
// writes all it gets round and round into a ring in its memory, and now and then a
// value to /tmp/ticks, as programs.sh wants them. /tmp/rings has where they are.
package main

import (
	"crypto/rand"
	"fmt"
	old "math/rand"
	second "math/rand/v2"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"
)

const size = 1 << 20 / 8

type ring struct {
	next atomic.Uint64 // where it writes next, in bytes
	all  [size]uint64
}

var rings []*ring

func busy(name string, r *ring, one func() uint64, ticks *os.File) {
	runtime.LockOSThread()
	at := 0
	for turn := 0; ; turn++ {
		for range 1024 {
			r.all[at] = one()
			at = (at + 1) % size
			r.next.Store(uint64(at) * 8)
		}
		if turn%64 == 0 { // each line is a generator, a value and the tick it was made in: see app.js
			fmt.Fprintf(ticks, "%s.begins %d %d\n", name, time.Now().UnixMilli(), turn)
			fmt.Fprintf(ticks, "%s.value %016x%016x %d\n", name, one(), one(), turn)
		}
		time.Sleep(time.Duration(50+turn*7%100) * time.Microsecond)
	}
}

// brief are threads that begin and end all the time, each with a new generator.
func brief() {
	for {
		done := make(chan bool)
		go func() {
			runtime.LockOSThread() // and is never let go, so that the thread ends
			second.Uint64()
			close(done)
		}()
		<-done
		time.Sleep(20 * time.Millisecond)
	}
}

// parts takes bytes, so that some of a number is left most of the time.
func parts(from *old.Rand, ticks *os.File) {
	for turn := 0; ; turn++ {
		var some [17]byte
		from.Read(some[:])
		fmt.Fprintf(ticks, "go-read.begins %d %d\ngo-read.value %x %d\n", time.Now().UnixMilli(), turn, some, turn)
		time.Sleep(2 * time.Millisecond)
	}
}

// reuse gives up many generators, and puts other things where they were, of which
// it knows what they must be.
func reuse(ticks *os.File) {
	text := func(i, long int) string { return strings.Repeat(fmt.Sprintf("%d is here. ", i), long/8+1)[:long] }
	for turn := 0; ; turn++ {
		for range 600 {
			given = old.NewSource(int64(second.Uint64()))
			given.Int63()
		}
		given = nil
		runtime.GC()
		var things [][]byte
		for i := range 400 {
			things = append(things, []byte(text(i, []int{16, 40, 100, 500, 2000, 9000}[i%6])))
			if i%50 == 0 {
				runtime.GC()
			}
		}
		for range 20 {
			time.Sleep(20 * time.Millisecond)
			said := "whole"
			for i, thing := range things {
				if string(thing) != text(i, len(thing)) {
					said = "broken"
				}
			}
			fmt.Fprintf(ticks, "go-reuse.begins %d %d\ngo-reuse.data %s %d\n", time.Now().UnixMilli(), turn, said, turn)
		}
	}
}

var given old.Source // so that each is in the memory for all, and not on a stack

func main() {
	ticks, err := os.OpenFile("/tmp/ticks", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0666)
	if err != nil {
		panic(err)
	}
	places, _ := os.Create("/tmp/rings")
	var seed [32]byte
	rand.Read(seed[:])
	own, source := second.New(second.NewChaCha8(seed)), old.New(old.NewSource(int64(seed[0])<<32|time.Now().UnixNano()))
	for i, one := range []func() uint64{second.Uint64, second.Uint64, second.Uint64, old.Uint64, old.Uint64, own.Uint64, source.Uint64} {
		r := new(ring)
		rings = append(rings, r)
		fmt.Fprintf(places, "%x\n", uintptr(unsafe.Pointer(r)))
		go busy(fmt.Sprintf("go-%d", i), r, one, ticks)
	}
	go brief()
	go reuse(ticks)
	go parts(old.New(old.NewSource(int64(seed[1])<<32|time.Now().UnixNano())), ticks)
	select {}
}
