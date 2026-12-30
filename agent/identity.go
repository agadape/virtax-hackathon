package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// What a machine is known by, besides random numbers that it is yet to make: its
// machine-id, and the keys that its SSH server shows to those who connect. A copy has
// those of the machine it was copied from. With "identity" it gets its own before
// anything of the application runs in it.
const (
	kindID  = "machine-id"
	kindSSH = "ssh-host-key"
)

var (
	machineIDs = []string{"etc/machine-id", "var/lib/dbus/machine-id"}
	isID       = regexp.MustCompile(`^[0-9a-f]{32}\n?$`)
	setting    = regexp.MustCompile(`(?i)^\s*(HostKey|HostCertificate)[\s=]+(?:"([^"]+)"|([^"\s]+))`)
	include    = regexp.MustCompile(`(?i)^\s*Include[\s=]+(.+)`)
)

// place is a file system that processes of the application see, and the SSH servers
// in it. Nothing of the application runs, so nothing in it changes meanwhile.
type place struct {
	*os.Root
	servers []sshServer
}

type sshServer struct {
	pid  int
	args []string
	cut  bool // whether there may have been more of them
}

// places are the file systems of all that runs, each once.
func places() (all []*place, err error) {
	known := map[[2]uint64]*place{}
	for _, pid := range applicationPids() {
		dir := fmt.Sprintf("/proc/%d/root", pid)
		info, err := os.Stat(dir)
		if err != nil {
			continue // it ended
		}
		is := info.Sys().(*syscall.Stat_t)
		at := known[[2]uint64{uint64(is.Dev), is.Ino}]
		if at == nil {
			root, err := os.OpenRoot(dir)
			if err != nil {
				return all, err
			}
			at = &place{Root: root}
			known[[2]uint64{uint64(is.Dev), is.Ino}] = at
			all = append(all, at)
		}
		exe, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
		said, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if args, cut := listener(exe, said); args != nil {
			at.servers = append(at.servers, sshServer{pid, args, cut})
		}
	}
	return all, nil
}

// listener is what the SSH server was started with that waits for connections, and
// nothing for a process that serves one. The server writes what it does over its
// arguments, with these in it: "sshd: /usr/sbin/sshd -D [listener] 0 of 10-100 startups".
// It writes no more than there is room for, which was that of its arguments and its
// environment. Alpine has servers of other names too: sshd.pam and sshd.krb5.
func listener(exe string, said []byte) (args []string, cut bool) {
	name := strings.TrimSuffix(path.Base(exe), " (deleted)")
	if name != "sshd" && !strings.HasPrefix(name, "sshd.") {
		return nil, false
	}
	args = strings.Split(strings.TrimRight(string(said), "\x00"), "\x00")
	if head, title, is := strings.Cut(args[0], ": "); is && strings.HasPrefix(head, "sshd") {
		if !strings.HasPrefix(title, "/") { // it tells of a user, or "[accepted]"
			return nil, false
		}
		args = strings.Fields(title)
		end := slices.IndexFunc(args, func(s string) bool { return s[0] == '[' })
		if cut = end < 0; !cut {
			args = args[:end]
		}
	}
	for _, o := range options(args) {
		if strings.ContainsRune("iRtTG", o.is) { // it serves one, or only looks at its settings
			return nil, false
		}
	}
	return args, cut
}

type option struct {
	is    rune
	value string
}

// options are those that an SSH server was started with. Several may stand in one
// word, as in "-Def /config/sshd_config".
func options(args []string) (all []option) {
	for i := 1; i < len(args); i++ {
		if len(args[i]) < 2 || args[i][0] != '-' {
			continue
		}
		for at, is := range args[i][1:] {
			if !strings.ContainsRune("CEbcfghkopu", is) {
				all = append(all, option{is, ""})
				continue
			}
			value := args[i][at+2:]
			if value == "" && i+1 < len(args) {
				i++
				value = args[i]
			}
			for is == 'o' && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") { // "HostKey /key" was one word
				i++
				value += " " + args[i]
			}
			all = append(all, option{is, value})
			break
		}
	}
	return all
}

// real is a path without links. os.Root follows none that begins with a slash, for
// it cannot know whose root is meant.
func (p *place) real(name string) (string, error) {
	todo, at := strings.Split(strings.Trim(path.Clean("/"+name), "/"), "/"), "."
	for links := 0; len(todo) > 0; {
		next := path.Join(at, todo[0])
		if todo[0] == ".." {
			next = strings.TrimPrefix(path.Dir("/"+at), "/")
		}
		info, err := p.Lstat(or(next, "."))
		if err != nil {
			return "", err
		}
		todo = todo[1:]
		if info.Mode()&fs.ModeSymlink == 0 {
			at = or(next, ".")
			continue
		}
		if links++; links > 40 {
			return "", syscall.ELOOP
		}
		to, err := p.Readlink(next)
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(to, "/") {
			at = "."
		}
		todo = append(strings.FieldsFunc(to, func(r rune) bool { return r == '/' }), todo...)
	}
	return at, nil
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func (p *place) read(name string) ([]byte, error) {
	at, err := p.real(name)
	if err != nil {
		return nil, err
	}
	return p.ReadFile(at)
}

// replace writes a file anew, with the same owner and rights.
func (p *place) replace(name string, b []byte) error {
	at, err := p.real(name)
	if err != nil {
		return err
	}
	info, err := p.Stat(at)
	if err != nil {
		return err
	}
	is, beside := info.Sys().(*syscall.Stat_t), at+".forkaudit"
	p.Remove(beside)
	f, err := p.OpenFile(beside, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(b)
		err = errors.Join(err, f.Chown(int(is.Uid), int(is.Gid)), f.Chmod(info.Mode().Perm()), f.Close())
		if err == nil {
			err = p.Rename(beside, at)
		}
		if err == nil {
			return nil
		}
		p.Remove(beside)
	}
	// A file that is mounted by itself cannot be put in the place of another.
	f, second := p.OpenFile(at, os.O_WRONLY|os.O_TRUNC, 0)
	if second != nil {
		return errors.Join(err, second)
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Close())
}

// hostKeys are the files of the keys that an SSH server of this place shows, or
// would when it is started.
func (p *place) hostKeys() (all []string, err error) {
	add := func(name string) {
		if at, err := p.real(name); err == nil && !slices.Contains(all, at) {
			if info, err := p.Stat(at); err == nil && info.Mode().IsRegular() {
				all = append(all, at)
			}
		}
	}
	// One setting of the server's, from its files or from what it was started with.
	set := func(line string) {
		m := setting.FindStringSubmatch(line)
		if m == nil {
			return
		}
		value := m[2] + m[3]
		switch {
		case strings.EqualFold(value, "none"):
		case strings.EqualFold(m[1], "HostCertificate"):
			err = errors.Join(err, fmt.Errorf("there is a certificate for a key, %s, which another key would not have", value))
		case !path.IsAbs(value):
			err = errors.Join(err, fmt.Errorf("the key %s is named without its directory", value))
		default:
			add(value)
		}
	}
	for _, name := range p.glob("/etc/ssh/ssh_host_*_key") {
		add(name)
	}
	p.configured("/etc/ssh/sshd_config", 0, set)
	for _, s := range p.servers {
		if s.cut {
			err = errors.Join(err, fmt.Errorf("with what the SSH server in process %d was started cannot be seen", s.pid))
		}
		for _, o := range options(s.args) {
			switch o.is {
			case 'f':
				if !path.IsAbs(o.value) || !p.configured(o.value, 0, set) {
					err = errors.Join(err, fmt.Errorf("the settings of the SSH server in process %d cannot be read: %s", s.pid, o.value))
				}
			case 'h':
				set("HostKey=" + o.value)
			case 'c':
				set("HostCertificate=" + o.value)
			case 'o':
				set(o.value)
			}
		}
		if len(all) == 0 {
			err = errors.Join(err, fmt.Errorf("the keys of the SSH server in process %d were not found", s.pid))
		}
	}
	return all, err
}

func (p *place) glob(pattern string) (all []string) {
	dir, err := p.real(path.Dir(pattern))
	if err != nil {
		return nil
	}
	entries, _ := fs.ReadDir(p.FS(), dir)
	for _, e := range entries {
		if fits, _ := filepath.Match(path.Base(pattern), e.Name()); fits {
			all = append(all, path.Join("/", dir, e.Name()))
		}
	}
	return all
}

// configured goes through a file of the server's settings, and those that it includes.
// It answers whether it could be read.
func (p *place) configured(name string, depth int, set func(string)) bool {
	b, err := p.read(name)
	if err != nil || depth > 8 {
		return false
	}
	for line := range strings.Lines(string(b)) {
		set(line)
		if m := include.FindStringSubmatch(line); m != nil {
			for _, pattern := range strings.Fields(m[1]) {
				if pattern = strings.Trim(pattern, `"`); !path.IsAbs(pattern) {
					pattern = path.Join("/etc/ssh", pattern)
				}
				for _, one := range p.glob(pattern) {
					p.configured(one, depth+1, set)
				}
			}
		}
	}
	return true
}

// takeFrom cuts the next string off a message of SSH's.
func takeFrom(b *[]byte) []byte {
	if len(*b) < 4 {
		return nil
	}
	n := binary.BigEndian.Uint32(*b)
	if uint64(n) > uint64(len(*b)-4) {
		return nil
	}
	is := (*b)[4 : 4+n]
	*b = (*b)[4+n:]
	return is
}

func sshString[T string | []byte](to []byte, s T) []byte {
	return append(binary.BigEndian.AppendUint32(to, uint32(len(s))), s...)
}

func sshNumber(to []byte, n *big.Int) []byte {
	b := n.Bytes()
	if len(b) > 0 && b[0] >= 0x80 {
		b = append([]byte{0}, b...)
	}
	return sshString(to, b)
}

const sshMagic = "openssh-key-v1\x00"

// publicPart is what a private key's file, or the one beside it, says of the key.
func publicPart(private, public []byte) ([]byte, error) {
	if block, _ := pem.Decode(private); block != nil && bytes.HasPrefix(block.Bytes, []byte(sshMagic)) {
		b := block.Bytes[len(sshMagic):]
		cipher := takeFrom(&b)
		takeFrom(&b)
		takeFrom(&b)
		if len(b) < 4 || string(cipher) != "none" {
			return nil, errors.New("it is encrypted")
		}
		b = b[4:]
		if is := takeFrom(&b); is != nil {
			return is, nil
		}
	}
	if fields := bytes.Fields(public); len(fields) > 1 {
		return base64.StdEncoding.DecodeString(string(fields[1]))
	}
	return nil, errors.New("it is in a form that the agent cannot read")
}

// another makes a key of the same kind and strength, as the files of OpenSSH's.
func another(public []byte, comment string) (private, line []byte, err error) {
	b := public
	kind := string(takeFrom(&b))
	open, secret := sshString(nil, kind), sshString(nil, kind)
	switch kind {
	case "ssh-ed25519":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		open = sshString(open, []byte(pub))
		secret = sshString(sshString(secret, []byte(pub)), []byte(priv))
	case "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
		name := strings.TrimPrefix(kind, "ecdsa-sha2-")
		key, err := map[string]ecdh.Curve{"nistp256": ecdh.P256(), "nistp384": ecdh.P384(), "nistp521": ecdh.P521()}[name].GenerateKey(rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		open = sshString(sshString(open, name), key.PublicKey().Bytes())
		secret = sshString(sshString(secret, name), key.PublicKey().Bytes())
		secret = sshNumber(secret, new(big.Int).SetBytes(key.Bytes()))
	case "ssh-rsa":
		takeFrom(&b)
		bits := new(big.Int).SetBytes(takeFrom(&b)).BitLen()
		key, err := rsa.GenerateKey(rand.Reader, max(bits, 2048))
		if err != nil {
			return nil, nil, err
		}
		e := big.NewInt(int64(key.E))
		open = sshNumber(sshNumber(open, e), key.N)
		for _, n := range []*big.Int{key.N, e, key.D, key.Precomputed.Qinv, key.Primes[0], key.Primes[1]} {
			secret = sshNumber(secret, n)
		}
	default:
		return nil, nil, fmt.Errorf("the agent makes no key of the kind %q", kind)
	}
	check := fresh(4)
	secret = sshString(slices.Concat(check, check, secret), comment)
	for i := byte(1); len(secret)%8 != 0; i++ {
		secret = append(secret, i)
	}
	whole := sshString(sshString(sshString([]byte(sshMagic), "none"), "none"), "")
	whole = sshString(sshString(binary.BigEndian.AppendUint32(whole, 1), open), secret)
	private = pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: whole})
	return private, []byte(strings.TrimSpace(kind+" "+base64.StdEncoding.EncodeToString(open)+" "+comment) + "\n"), nil
}

// renewKey puts another key in the place of one.
func (p *place) renewKey(name string) error {
	private, err := p.ReadFile(name)
	if err != nil {
		return err
	}
	beside, _ := p.read(name + ".pub")
	if _, err := p.real(name + "-cert.pub"); err == nil {
		return errors.New("there is a certificate for it, which another key would not have")
	}
	public, err := publicPart(private, beside)
	if err != nil {
		return err
	}
	comment := ""
	if fields := bytes.Fields(beside); len(fields) > 2 {
		comment = string(bytes.Join(fields[2:], []byte(" ")))
	}
	private, line, err := another(public, comment)
	if err != nil {
		return err
	}
	if err := p.replace(name, private); err != nil || beside == nil {
		return err
	}
	return p.replace(name+".pub", line)
}

// renewIDs writes another machine-id wherever there is one. Where two files had the
// same one, they have the same one again.
func (p *place) renewIDs() (n int, err error) {
	id := fresh(16)
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80 // as systemd makes them
	done := []string{}
	for _, name := range machineIDs {
		at, err := p.real(name)
		if err != nil || slices.Contains(done, at) {
			continue
		}
		if was, err := p.ReadFile(at); err != nil || !isID.Match(was) {
			continue // a program that needs one makes it when it is started
		}
		if err := p.replace(at, []byte(hex.EncodeToString(id)+"\n")); err != nil {
			return n, fmt.Errorf("/%s: %w", at, err)
		}
		done, n = append(done, at), 1
	}
	return n, nil
}

// copied is how much of an identity there is that came with the copy.
func (p *place) copied() (ids, keys int) {
	for _, name := range machineIDs {
		if was, err := p.read(name); err == nil && isID.Match(was) {
			ids = 1
		}
	}
	files, _ := p.hostKeys()
	return ids, len(files)
}

// readAgain has an SSH server read its keys again, once it goes on. One that is still
// starting does not wait for that signal yet, and would end by it, or take no notice.
func readAgain(pid int) error {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return err
	}
	_, caught, _ := strings.Cut(string(b), "\nSigCgt:")
	caught, _, _ = strings.Cut(strings.TrimSpace(caught), "\n")
	if signals, err := strconv.ParseUint(caught, 16, 64); err != nil || signals>>(syscall.SIGHUP-1)&1 == 0 {
		return fmt.Errorf("the SSH server in process %d was still starting", pid)
	}
	return syscall.Kill(pid, syscall.SIGHUP)
}

// becomeAnother gives this copy an identity of its own, or tells that it has none.
// It answers whether the application may run.
func (g *guard) becomeAnother() bool {
	if g.report.Identity != nil {
		return true
	}
	start, wanted := time.Now(), g.settings().Identity
	all, err := places()
	defer func() {
		for _, p := range all {
			p.Close()
		}
	}()
	has := map[string]int{}
	for _, p := range all {
		if !wanted {
			ids, keys := p.copied()
			has[kindID], has[kindSSH] = has[kindID]+ids, has[kindSSH]+keys
			continue
		}
		n, failed := p.renewIDs()
		has[kindID] += n
		files, unfound := p.hostKeys()
		err = errors.Join(err, failed, unfound)
		var each sync.WaitGroup
		wrong := make([]error, len(files))
		for i, name := range files {
			each.Add(1)
			go func() {
				defer each.Done()
				if err := p.renewKey(name); err != nil {
					wrong[i] = fmt.Errorf("/%s: %w", name, err)
				}
			}()
		}
		each.Wait()
		err = errors.Join(err, errors.Join(wrong...))
		has[kindSSH] += len(files)
		// The server has its keys in memory too. It reads them again before it waits for
		// anyone else, for a signal comes to it first when it goes on.
		for _, s := range p.servers {
			err = errors.Join(err, readAgain(s.pid))
		}
	}
	if !wanted {
		if has[kindID]+has[kindSSH] > 0 {
			g.note("this copy has the machine-id (%d) and the SSH host keys (%d) of the machine it was copied from: with \"identity\" it gets its own", has[kindID], has[kindSSH])
		}
		return true
	}
	if err != nil {
		g.refuse("this copy did not get an identity of its own: %v", err)
		return false
	}
	g.report.Identity, g.report.IdentityMs = has, ms(start)
	return true
}
