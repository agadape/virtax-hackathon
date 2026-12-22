// Spike: a guest service that holds the application still across a fork and
// gives its random generators fresh state before it runs again.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const group = "/run/mend-cgroup"

type config struct{ Freeze, Mend bool }

var (
	mu      sync.Mutex
	conf    config
	reseeds int
	journal *os.File
)

func logf(f string, a ...any) {
	line := fmt.Sprintf(f, a...)
	fmt.Println(line)
	if journal != nil {
		fmt.Fprintln(journal, line)
	}
}

// apps are the processes in another pid namespace than this one: the machine's own program.
func apps() (pids []int) {
	own, _ := os.Readlink("/proc/self/ns/pid")
	all, _ := filepath.Glob("/proc/[0-9]*")
	for _, dir := range all {
		if ns, err := os.Readlink(dir + "/ns/pid"); err == nil && ns != own {
			if pid, err := strconv.Atoi(filepath.Base(dir)); err == nil {
				pids = append(pids, pid)
			}
		}
	}
	return
}

func ticks() int {
	for _, pid := range apps() {
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/root/tmp/ticks", pid)); err == nil {
			return bytes.Count(b, []byte("\n"))
		}
	}
	return -1
}

func frozen() bool {
	b, _ := os.ReadFile(group + "/app/cgroup.events")
	return strings.Contains(string(b), "frozen 1")
}

func freeze() error {
	os.MkdirAll(group, 0o755)
	if _, err := os.Stat(group + "/cgroup.procs"); err != nil {
		if err := syscall.Mount("cgroup2", group, "cgroup2", 0, ""); err != nil {
			return fmt.Errorf("mount: %w", err)
		}
	}
	os.Mkdir(group+"/app", 0o755)
	for _, pid := range apps() {
		if err := os.WriteFile(group+"/app/cgroup.procs", []byte(strconv.Itoa(pid)), 0); err != nil {
			return fmt.Errorf("move %d: %w", pid, err)
		}
	}
	if err := os.WriteFile(group+"/app/cgroup.freeze", []byte("1"), 0); err != nil {
		return err
	}
	for i := 0; i < 2000; i++ {
		if frozen() {
			return nil
		}
		time.Sleep(time.Millisecond)
	}
	return fmt.Errorf("not frozen in 2 s")
}

func thaw() { logf("thaw err=%v", os.WriteFile(group+"/app/cgroup.freeze", []byte("0"), 0)) }

// vmReseeds counts the kernel's own reseeds because the machine was copied.
func vmReseeds() int {
	fd, err := syscall.Open("/dev/kmsg", syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return -1
	}
	defer syscall.Close(fd)
	n, buf := 0, make([]byte, 8192)
	for {
		k, err := syscall.Read(fd, buf)
		if err == syscall.EPIPE {
			continue
		}
		if err != nil || k <= 0 {
			return n
		}
		if bytes.Contains(buf[:k], []byte("reseeded due to virtual machine fork")) {
			n++
		}
	}
}

func hook(moment byte) {
	mu.Lock()
	defer mu.Unlock()
	t := time.Now()
	switch moment {
	case 0:
		reseeds = vmReseeds()
		if conf.Freeze {
			err := freeze()
			logf("before-capture froze in %v err=%v ticks=%d", time.Since(t), err, ticks())
			go thawSource()
		} else {
			logf("before-capture observed ticks=%d", ticks())
		}
	case 1:
		logf("after-start frozen=%v ticks=%d", frozen(), ticks())
		for vmReseeds() <= reseeds && time.Since(t) < 2*time.Second {
			time.Sleep(time.Millisecond)
		}
		logf("after-start kernel reseeded=%v waited %v", vmReseeds() > reseeds, time.Since(t))
		if conf.Mend {
			for _, pid := range apps() {
				mend(pid)
			}
		}
		if conf.Freeze {
			thaw()
		}
		logf("after-start done in %v", time.Since(t))
	}
}

// thawSource lets the captured machine go on once the caller says the capture is over.
func thawSource() {
	for {
		for _, pid := range apps() {
			if _, err := os.Stat(fmt.Sprintf("/proc/%d/root/tmp/captured", pid)); err == nil {
				thaw()
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// field reads a string field of a protobuf message whose fields are all strings or numbers.
func field(b []byte, want uint64) []byte {
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		b = b[n:]
		v, n := binary.Uvarint(b)
		b = b[n:]
		if tag&7 == 2 {
			if tag>>3 == want {
				return b[:v]
			}
			b = b[v:]
		}
	}
	return nil
}

func serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if len(body) >= 5 {
		body = body[5:]
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/Configure"):
		mu.Lock()
		json.Unmarshal(field(body, 1), &conf)
		mu.Unlock()
		logf("configured %+v uid=%d", conf, os.Getuid())
	case strings.HasSuffix(r.URL.Path, "/Hook"):
		var m byte
		if len(body) >= 2 {
			m = body[1]
		}
		hook(m)
	}
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Trailer", "Grpc-Status")
	w.Write([]byte{0, 0, 0, 0, 2, 8, 1})
	w.Header().Set("Grpc-Status", "0")
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "pid" {
		pid, _ := strconv.Atoi(os.Args[2])
		mend(pid)
		time.Sleep(1200 * time.Millisecond)
		return
	}
	journal, _ = os.OpenFile("/tmp/mend.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	path := os.Args[len(os.Args)-1]
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		panic(err)
	}
	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	panic((&http.Server{Handler: http.HandlerFunc(serve), Protocols: p}).Serve(l))
}
