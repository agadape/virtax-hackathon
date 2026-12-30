package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// inFiles is a place in a directory of the test's own.
func inFiles(t *testing.T, files map[string]string, links map[string]string) (*place, string) {
	dir := t.TempDir()
	for name, text := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range links {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return &place{Root: root}, dir
}

// keygen is OpenSSH's own word on a key.
func keygen(t *testing.T, input string, args ...string) string {
	t.Helper()
	c := exec.Command("ssh-keygen", args...)
	c.Stdin = strings.NewReader(input)
	said, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("ssh-keygen %v: %v: %s", args, err, said)
	}
	return string(said)
}

func TestListener(t *testing.T) {
	for _, c := range []struct{ exe, said, want string }{
		{"/usr/sbin/sshd.pam", "sshd.pam: /usr/sbin/sshd.pam -D [listener] 0 of 10-100 startups", "/usr/sbin/sshd.pam -D"},
		{"/usr/sbin/sshd", "sshd: /usr/sbin/sshd -De [liste", "/usr/sbin/sshd -De"},
		{"/usr/sbin/sshd", "sshd: /usr/sbin/sshd -D -f /conf", "/usr/sbin/sshd -D -f /conf (cut)"},
		{"/usr/sbin/sshd", "sshd: [accepted]", ""},
		{"/usr/sbin/sshd", "/usr/sbin/sshd\x00-D\x00-R\x00", ""},
		{"/usr/sbin/sshd", "/usr/sbin/sshd\x00-ei\x00", ""},
		{"/usr/sbin/sshd", "sshd: /usr/sbin/sshd -D -f /config/sshd_config [listener] 0 of 10-100 startups", "/usr/sbin/sshd -D -f /config/sshd_config"},
		{"/usr/sbin/sshd (deleted)", "/usr/sbin/sshd\x00-D\x00", "/usr/sbin/sshd -D"},
		{"/usr/sbin/sshd", "sshd: root [priv]", ""},
		{"/usr/sbin/sshd", "sshd: root@pts/0", ""},
		{"/usr/sbin/sshd", "/usr/sbin/sshd\x00-i\x00", ""},
		{"/usr/lib/openssh/sshd-session", "sshd-session: root [priv]", ""},
		{"/usr/bin/redis-server", "redis-server *:6379", ""},
	} {
		args, cut := listener(c.exe, []byte(c.said))
		got := strings.Join(args, " ")
		if cut {
			got += " (cut)"
		}
		if got != c.want {
			t.Errorf("%s %q: %q", c.exe, c.said, got)
		}
	}
}

func TestRenewKeys(t *testing.T) {
	p, dir := inFiles(t, nil, nil)
	os.MkdirAll(dir+"/etc/ssh", 0o755)
	for _, c := range []struct {
		name string
		args []string
	}{
		{"ed25519", []string{"-t", "ed25519"}},
		{"ecdsa", []string{"-t", "ecdsa", "-b", "256"}},
		{"ecdsa384", []string{"-t", "ecdsa", "-b", "384"}},
		{"ecdsa521", []string{"-t", "ecdsa", "-b", "521"}},
		{"rsa", []string{"-t", "rsa", "-b", "3072"}},
		{"old", []string{"-t", "rsa", "-b", "2048", "-m", "PEM"}},
	} {
		file := dir + "/etc/ssh/ssh_host_" + c.name + "_key"
		keygen(t, "", append(c.args, "-q", "-N", "", "-C", "root@a machine", "-f", file)...)
		os.Chmod(file+".pub", 0o644)
		private, _ := os.ReadFile(file)
		public, _ := os.ReadFile(file + ".pub")
		about := strings.Fields(keygen(t, "", "-l", "-f", file+".pub"))
		if err := p.renewKey("etc/ssh/ssh_host_" + c.name + "_key"); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		newPrivate, _ := os.ReadFile(file)
		newPublic, _ := os.ReadFile(file + ".pub")
		if bytes.Equal(private, newPrivate) || bytes.Equal(public, newPublic) {
			t.Errorf("%s is the same", c.name)
		}
		// The same strength, kind and comment, but for another key.
		now := strings.Fields(keygen(t, "", "-l", "-f", file+".pub"))
		if now[1] == about[1] || now[0] != about[0] || !slices.Equal(now[2:], about[2:]) {
			t.Errorf("%s was %v and is %v", c.name, about, now)
		}
		if of := strings.Fields(keygen(t, "", "-y", "-f", file)); of[1] != strings.Fields(string(newPublic))[1] {
			t.Errorf("%s: the public key is of another", c.name)
		}
		signed := dir + "/signed"
		os.WriteFile(signed, []byte("a message"), 0o600)
		os.Remove(signed + ".sig")
		keygen(t, "", "-Y", "sign", "-n", "file", "-f", file, signed)
		keygen(t, "a message", "-Y", "check-novalidate", "-n", "file", "-s", signed+".sig")
		for name, want := range map[string]os.FileMode{file: 0o600, file + ".pub": 0o644} {
			if info, err := os.Stat(name); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %v, %v", name, info.Mode(), err)
			}
		}
	}
	file := dir + "/etc/ssh/ssh_host_ed25519_key"
	was, _ := os.ReadFile(file)
	os.WriteFile(file+"-cert.pub", []byte("a certificate"), 0o644)
	if err := p.renewKey("etc/ssh/ssh_host_ed25519_key"); err == nil {
		t.Error("a key with a certificate was renewed")
	}
	os.Remove(file + "-cert.pub")
	keygen(t, "", "-p", "-q", "-P", "", "-N", "secret", "-f", file)
	if err := p.renewKey("etc/ssh/ssh_host_ed25519_key"); err == nil {
		t.Error("an encrypted key was renewed")
	}
	if len(was) == 0 {
		t.Error("there was no key")
	}
}

func TestHostKeys(t *testing.T) {
	p, _ := inFiles(t, map[string]string{
		"etc/ssh/ssh_host_rsa_key":     "a key",
		"etc/ssh/ssh_host_rsa_key.pub": "its public part",
		"etc/ssh/sshd_config":          "#HostKey /etc/ssh/not\nInclude sshd_config.d/*.conf\nHostKeyAlgorithms x\n",
		"etc/ssh/sshd_config.d/a.conf": "hostkey \"/data/keys/one\"\nInclude /etc/ssh/sshd_config\n",
		"data/keys/one":                "a key",
		"config/sshd_config":           "HostKey=/keys/two\nHostKey /keys/missing\nHostKey \"/keys/in a drawer\"\nHostKey none\n",
		"data/keys/two":                "a key",
		"data/keys/three":              "a key",
		"data/keys/four":               "a key",
		"data/keys/in a drawer":        "a key",
		"signed/sshd_config":           "HostCertificate /keys/two-cert.pub\n",
	}, map[string]string{"keys": "/data/keys", "data/keys/again": "../../data/./keys/three", "data/keys/loop": "loop"})
	want := []string{"etc/ssh/ssh_host_rsa_key", "data/keys/one"}
	if got, err := p.hostKeys(); err != nil || !slices.Equal(got, want) {
		t.Error(got, err)
	}
	p.servers = []sshServer{{1, []string{"/usr/sbin/sshd", "-Def", "/config/sshd_config", "-h", "/keys/again", "-oHostKey=/keys/loop", "-o", "HostKey", "/keys/four"}, false}}
	if got, err := p.hostKeys(); err != nil || !slices.Equal(got, append(want, "data/keys/two", "data/keys/in a drawer", "data/keys/three", "data/keys/four")) {
		t.Error(got, err)
	}
	// Each of these shows a key that the agent does not know of, though there are others.
	for _, args := range []string{"-f /config/gone", "-f config/sshd_config", "-f /signed/sshd_config", "-c /keys/two-cert.pub", "-h keys/two", "(cut)"} {
		p.servers = []sshServer{{1, append([]string{"/usr/sbin/sshd"}, strings.Fields(args)...), args == "(cut)"}}
		if _, err := p.hostKeys(); err == nil {
			t.Error("nothing is said of ", args)
		}
	}
	p, _ = inFiles(t, nil, nil)
	if got, err := p.hostKeys(); err != nil || got != nil {
		t.Error(got, err)
	}
	p.servers = []sshServer{{1, []string{"/usr/sbin/sshd"}, false}}
	if _, err := p.hostKeys(); err == nil {
		t.Error("a server whose keys are nowhere is said to be fine")
	}
}

func TestRenewIDs(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef\n"
	for name, c := range map[string]struct {
		files, links map[string]string
		n            int
	}{
		"one":     {map[string]string{"etc/machine-id": id}, map[string]string{"var/lib/dbus/machine-id": "/etc/machine-id"}, 1},
		"two":     {map[string]string{"etc/machine-id": id, "var/lib/dbus/machine-id": id}, nil, 1},
		"away":    {map[string]string{"data/id": id}, map[string]string{"etc/machine-id": "/data/id"}, 1},
		"none":    {map[string]string{"etc/passwd": ""}, nil, 0},
		"not yet": {map[string]string{"etc/machine-id": "uninitialized\n"}, nil, 0},
	} {
		p, dir := inFiles(t, c.files, c.links)
		n, err := p.renewIDs()
		if n != c.n || err != nil {
			t.Errorf("%s: %d, %v", name, n, err)
		}
		var now []string
		for file, was := range c.files {
			b, _ := os.ReadFile(filepath.Join(dir, file))
			if (string(b) == was) != (c.n == 0) || c.n > 0 && !isID.Match(b) {
				t.Errorf("%s: %s is %q", name, file, b)
			}
			now = append(now, string(b))
		}
		if len(slices.Compact(now)) != 1 {
			t.Errorf("%s: they differ: %q", name, now)
		}
		for link := range c.links {
			if info, err := os.Lstat(filepath.Join(dir, link)); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("%s: %s is no link any more", name, link)
			}
		}
	}
}

// Servers as they are, each with a key of its own that must be another afterwards.
func TestRealServers(t *testing.T) {
	const sshd = "/usr/sbin/sshd"
	if _, err := os.Stat(sshd); err != nil {
		t.Skip("there is no SSH server here")
	}
	ask := func(port string) string {
		for range 50 {
			said, _ := exec.Command("ssh-keyscan", "-T", "2", "-t", "ed25519", "-p", port, "127.0.0.1").Output()
			if key := regexp.MustCompile(`(?m)^[^#\n]*ssh-ed25519 (\S+)`).FindSubmatch(said); key != nil {
				return string(key[1])
			}
			time.Sleep(100 * time.Millisecond)
		}
		return ""
	}
	for i, how := range []string{"SSHD -D -e -f DIR/config", "SSHD -Def DIR/config", "SSHD -D -f DIR/empty -h DIR/key", "SSHD -D -f DIR/empty -o HostKey\u00a0DIR/key", "PAM -D -f DIR/config", "env -i SSHD -D -f DIR/config"} {
		dir, port := t.TempDir(), strconv.Itoa(2300+i)
		keygen(t, "", "-t", "ed25519", "-q", "-N", "", "-f", dir+"/key")
		more := "Port " + port + "\nListenAddress 127.0.0.1\nPidFile none\nPerSourcePenalties no\n"
		os.WriteFile(dir+"/empty", []byte(more), 0o600)
		os.WriteFile(dir+"/config", []byte(more+"HostKey "+dir+"/key\n"), 0o600)
		b, _ := os.ReadFile(sshd)
		os.WriteFile(dir+"/sshd.pam", b, 0o755)
		args := strings.Fields(strings.NewReplacer("SSHD", sshd, "PAM", dir+"/sshd.pam", "DIR", dir, "\u00a0", "|").Replace(how))
		for i := range args {
			args[i] = strings.ReplaceAll(args[i], "|", " ")
		}
		c := exec.Command(args[0], args[1:]...)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan error, 1)
		go func() { ended <- c.Wait() }()
		was, root := ask(port), &place{}
		root.Root, _ = os.OpenRoot("/")
		exe, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", c.Process.Pid))
		said, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", c.Process.Pid))
		server, cut := listener(exe, said)
		if was == "" || server == nil {
			t.Errorf("%s: it shows %q, and calls itself %q", how, was, said)
		} else {
			root.servers = []sshServer{{c.Process.Pid, server, cut}}
			files, err := root.hostKeys()
			t.Logf("%s: %q, cut %v, %v, %v", how, server, cut, files, err)
			if !cut {
				if at := strings.TrimPrefix(dir, "/") + "/key"; !slices.Contains(files, at) || err != nil {
					t.Errorf("%s: its key is not among %v, %v", how, files, err)
				} else if err := errors.Join(root.renewKey(at), readAgain(c.Process.Pid)); err != nil {
					t.Errorf("%s: %v", how, err)
				}
				time.Sleep(300 * time.Millisecond)
				if now := ask(port); now == was || now == "" {
					t.Errorf("%s: it showed %q and shows %q", how, was, now)
				}
			} else if err == nil {
				t.Errorf("%s: nobody says that something is missing", how)
			}
		}
		root.Close()
		select {
		case err := <-ended:
			t.Errorf("%s: it ended: %v", how, err)
		default:
			c.Process.Kill()
			<-ended
		}
	}
}

// A server that is still starting would end by the signal.
func TestReadAgain(t *testing.T) {
	c := exec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- c.Wait() }()
	if err := readAgain(c.Process.Pid); err == nil {
		t.Error("a program that does not wait for the signal got it")
	}
	select {
	case err := <-ended:
		t.Error("it ended: ", err)
	case <-time.After(100 * time.Millisecond):
		c.Process.Kill()
	}
}
