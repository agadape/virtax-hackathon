// The forkaudit agent is a virtax guest service. It holds the application still
// from before a snapshot until its copied random generators have fresh state.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"strings"
	"time"
)

// version is the number of the image that this is published as.
const version = "1.1.0"

// firstString is the first length-delimited field of a protobuf message:
// ConfigureRequest.config, the only thing the agent reads from virtax's messages.
func firstString(b []byte) []byte {
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return nil
		}
		b = b[n:]
		v, n := binary.Uvarint(b)
		if n <= 0 {
			return nil
		}
		b = b[n:]
		if tag&7 != 2 {
			continue
		}
		if v > uint64(len(b)) {
			return nil
		}
		if tag>>3 == 1 {
			return b[:v]
		}
		b = b[v:]
	}
	return nil
}

func (g *guard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if len(body) >= 5 { // gRPC's frame: a flag and a length
		body = body[5:]
	}
	answer, status := []byte{8, 1}, "0"
	switch r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:] {
	case "Configure":
		g.configure(firstString(body))
	case "Hook":
		moment := byte(0)
		if len(body) >= 2 {
			moment = body[1]
		}
		switch moment {
		case 0:
			g.safely(g.beforeCapture)
		case 1:
			g.safely(g.afterFork)
		case 2:
			g.safely(g.afterWake)
		}
	case "Report":
		answer, _ = json.Marshal(g.now())
	default:
		answer, status = nil, "12"
	}
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Trailer", "Grpc-Status")
	w.Write(append(binary.BigEndian.AppendUint32([]byte{0}, uint32(len(answer))), answer...))
	// Sent now, the answer has no content-length. virtax's init passes that header on
	// with a body it has wrapped anew, whose length is another, and the call breaks.
	w.(http.Flusher).Flush()
	w.Header().Set("Grpc-Status", status)
}

// lines writes each line by itself: the kernel log refuses a long message whole.
type lines struct{ to io.Writer }

func (l lines) Write(b []byte) (int, error) {
	for line := range bytes.Lines(b) {
		l.to.Write(line[:min(len(line), 900)])
	}
	return len(b), nil
}

func main() {
	if console, err := os.OpenFile("/dev/kmsg", os.O_WRONLY, 0); err == nil {
		os.WriteFile("/proc/sys/kernel/printk_devkmsg", []byte("on\n"), 0) // not ten lines in five seconds
		// The kernel log is the only place in a machine where anyone can read it.
		log.SetOutput(lines{console})
		log.SetPrefix("forkaudit: ")
		log.SetFlags(0)
		debug.SetCrashOutput(console, debug.CrashOptions{})
	}
	os.WriteFile("/proc/self/oom_score_adj", []byte("-1000"), 0) // when memory runs out, the agent is the last to go
	g := &guard{report: report{State: "idle"}, libraries: map[string]library{}}
	g.mu.Lock() // whoever calls waits until the agent has recalled what was before
	path := os.Args[len(os.Args)-1]
	os.Remove(path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		panic(err)
	}
	g.recall()
	g.mu.Unlock()
	go func() {
		for ; ; time.Sleep(time.Second) {
			g.keepUp()
			g.learnMakers()
		}
	}()
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	panic((&http.Server{Handler: g, Protocols: protocols}).Serve(listener))
}
