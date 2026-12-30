// Takes the agent's precautions out of it, one at a time, and runs the unit tests
// that ought to notice. A test that passes all the same would prove nothing.
// usage: node test/broken.mjs   with Go 1.25 or later, on Linux
import { spawn } from "node:child_process";
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { availableParallelism, tmpdir } from "node:os";
import { join, resolve } from "node:path";

const agent = resolve(import.meta.dirname, "../agent");
// What goes wrong without it, the file, what is there, what is put in its place, and which tests.
const precautions = [
  ["a table of a Mersenne Twister is taken though its last word does not follow", "twister.go", "&^t.lost == 0", "&^t.lost >= 0", "TestTwister"],
  ["so is any that begins as one that several numbers seeded", "twister.go", "return t.seededByMany(w)", "return true", "TestTwister"],
  ["addresses are taken for random numbers", "twister.go", " && t.free(w, 0, t.n/2) && t.free(w, t.n/2, t.n)", "", "TestTwister$"],
  ["a table that is being made anew goes unnoticed", "twister.go", "if t.made(w, k) {", "if false && t.made(w, k) {", "TestTwister$"],
  ["a table is written over though it changed", "twister.go", "err != nil || !bytes.Equal(old, t.old)", "err != nil || old == nil", "TestTwister$"],
  ["Math.random is taken though the numbers do not follow from the state", "xorshift.go", "number(s0, s1, f) != store[i]", "false", "TestFollows|TestIsolateGenerators"],
  ["Math.random that is making its next numbers is taken for one at rest", "xorshift.go", "return f, last >= 0", "return f, false", "TestFollows"],
  ["a page's Math.random is taken though its state follows from no seed", "chromium.go", "if mix(^unmix(s0)) == s1 {", "if true {", "TestChromium"],
  ["Go's generator is taken though its numbers do not follow from its seed", "golang.go", "count <= goLast && made(count)", "count <= goLast", "TestGo$"],
  ["Go's generator is written over though it changed", "golang.go", "!ok || !bytes.Equal(now.old, t.old)", "!ok || now.old == nil", "TestGo$"],
  ["a table of rand.NewSource is taken in the middle of a step", "golang.go", "making = off == 1 || first < 0 || second < 0", "making = false", "TestGoSource"],
  ["any table of random numbers is taken for one of rand.NewSource", "golang.go", "if off > 1 || !p.isTable(goTable, w[i+1:]) {", "if !p.isTable(goTable, w[i+1:]) {", "TestGoSource"],
  ["a table that was given up is taken though a part of it is something else", "twister.go", "|| p.writable.has(v) || p.code.has(v)", "", "TestGivenUp"],
  ["so is one that lies in two things of Go's", "gospans.go", "return s.each > 0 && (part.from-s.from)/s.each != (part.to-1-s.from)/s.each", "return false", "TestGivenUp|TestGoSpans"],
  ["so is one that lies in what is unused and in what is used", "gospans.go", "if part.from < s.from || part.to > s.to {\n\t\treturn true", "if part.from < s.from || part.to > s.to {\n\t\treturn false", "TestGivenUp"],
  ["a generator is called abandoned while a thread computes", "threads.go", "return p.idle && looks >= 5", "return looks >= 5", "TestAbandoned"],
  ["a file as long as all of the memory is read whole", "system.go", "file.Blocks*512 < file.Size/2", "file.Blocks < 0", "TestHollow"],
  ["what looks like the rest of a number of Go's is taken for one", "golang.go", "err != nil || !p.code.has(is[3])", "err != nil", "TestGoLeft"],
  ["the same thing for two interfaces of any package is taken for math/rand's", "golang.go", "err != nil || string(of) != goRand", "err != nil || of == nil", "TestGoLeft"],
  ["any two interfaces of math/rand's are taken for these two", "golang.go", "err != nil || face[8] != functions", "err != nil", "TestGoLeft"],
  ["Rust's generator is taken though only its first numbers follow from its key", "rust.go", "bytes.Equal(bytesOf(near[j:j+rustWords]), rustBlocks(bytesOf(w[key:key+4]), v, rounds))", "bytesOf(nil) == nil", "TestRust$"],
  ["Rust's generator is written over though it changed", "rust.go", "err != nil || !bytes.Equal(old, t.old)", "err != nil", "TestRust$"],
  ["nobody looks whether a thread has the next key of Rust's in hand", "rust.go", "return slices.ContainsFunc(stack, in.has)", "return in.has(0)", "TestReseeds"],
  ["any AES key is taken for BoringSSL's", "boring.go", "if gave(7) != w[i+5] && gave(8) != w[i+5] {", "if false {", "TestBun|TestBoring"],
  ["an AES key is taken though its words do not follow", "boring.go", "if follow < aesWords-8 {", "if false {", "TestBun|TestBoring"],
  ["a store of random bytes is taken though what is given out is still in it", "bun.go", "case from+8 <= used && v != 0:", "case false:", "TestBun"],
  ["nobody looks whether anything leads to a Random of Java's", "javaplay.go", "if !o.objects[o.p.java.objects.number(t.play.object)].Load() {", "if false {", "TestJavaPlays"],
  ["a counter of the program's is taken for the state of a Random of Java's", "javaplay.go", "other != nil && other.Load()", "other == nil && false", "TestJavaPlays"],
  ["what a Random of Java's has of its own number is taken for another that has it", "javaplay.go", "if n := j.objects.number(v); uint64(n) != v {", "if n := j.objects.number(v); true {", "TestJavaPlays"],
  ["a Random of Java's is written over though it is another by now", "javaplay.go", "if !again || p.half(s.object+8) != s.class {", "if false && again {", "TestJavaPlays"],
  ["nobody looks whether a generator of Java's is about to get its first seed", "java.go", "return slices.ContainsFunc(p.stateless, func(t target) bool { return p.javaUses(t, threads, stacks) })", "return false", "TestSHA1PRNG"],
  ["a SHA1PRNG of Java's that is in the middle of many bytes is taken for none", "java.go", "given > sha1Length && b[0]&7 == 1", "given > sha1Length", "TestSHA1PRNG"],
  ["a SHA1PRNG of Java's is written over though it changed", "java.go", "b, err := p.read(j.object+8, len(t.old)); err != nil || !bytes.Equal(b, t.old)", "b, err := p.read(j.object+8, len(t.old)); err != nil || b == nil", "TestSHA1PRNG"],
  ["a key that a thread is making goes unnoticed", "threads.go", "case slices.ContainsFunc(places, p.keys.has) || !p.node && slices.ContainsFunc(stack, p.keys.has):", "case false:", "TestUses"],
  ["a thread in Rust's ChaCha goes unnoticed", "threads.go", "case slices.ContainsFunc(places, p.mixers.has):", "case false:", "TestUses"],
  ["a thread that waits is taken for one at work", "threads.go", "\t\tcase !thread.computing:\n\t\tcase slices.ContainsFunc(places, p.keys.has)", "\t\tcase slices.ContainsFunc(places, p.keys.has)", "TestUses"],
  ["glibc's random() is not known before its library knows where it is", "clib.go", "slices.ContainsFunc([]uint64{w[i], w[i+1], table, w[i+5]}, p.nowhere)", "p.nowhere(w[i]) && p.nowhere(w[i+5])", "TestRandomNotBegun"],
  ["random() is not known before its library has its data", "clib.go", "return nil, !begun", "return nil, false", "TestRandomNotBegun"],
  ["musl's random() is not known before its library knows where it is", "clib.go", "len(tables) == 0 && !known && full", "len(tables) == 9 && !known && full", "TestRandomNotBegun"],
  ["a random() that was never seeded is given a state", "clib.go", "err == nil && !bytes.Equal(old, unused)", "err == nil", "TestGlibcRandom|TestMuslRandom"],
  ["PHP's numbers are taken though they cannot be such", "programs.go", "if err != nil || !isPHP(was[0]) {", "if err != nil {", "TestKeptPHP"],
  ["any array is taken for a library's random bytes", "pools.go", "\tif !p.isRandom(from, length) {\n\t\treturn\n", "\tif from == 0 {\n\t\treturn\n", "TestPools"],
  ["numpy's generator is taken though its state does not point to itself", "numpy.go", "(s[0] == at+16 || s[0] == at+24) && s[0]%16 == 0", "s[0]%8 == 0 && p.writable.has(s[0])", "TestNumpy"],
  ["settings wait until the memory is looked through, and virtax does not tell of the copy", "guard.go", "	g.configMu.Lock()\n	g.config, g.given = c, true", "	g.mu.Lock()\n	g.mu.Unlock()\n	g.configMu.Lock()\n	g.config, g.given = c, true", "TestConfigure"],
  ["settings from before count for more than those of now", "comeback.go", "if !g.given {", "if true {", "TestConfigure"],
  ["a server's process that serves someone is taken for the one that waits", "identity.go", "if !strings.HasPrefix(title, \"/\") {", "if title == \"\" {", "TestListener"],
  ["Alpine's SSH servers of other names are not known", "identity.go", "if name != \"sshd\" && !strings.HasPrefix(name, \"sshd.\") {", "if name != \"sshd\" {", "TestListener"],
  ["an SSH server that is still starting is ended by the signal", "identity.go", "err != nil || signals>>(syscall.SIGHUP-1)&1 == 0", "err != nil || signals == 1", "TestReadAgain"],
  ["nobody says that a certificate names a key", "identity.go", "\t\tcase strings.EqualFold(m[1], \"HostCertificate\"):\n\t\t\terr = errors.Join(err, ", "\t\tcase strings.EqualFold(m[1], \"HostCertificate\"):\n\t\t\t_ = errors.Join(err, ", "TestHostKeys"],
  ["nobody says that some of what a server was started with is missing", "identity.go", "if s.cut {", "if false && s.cut {", "TestHostKeys"],
  ["a host key is renewed though a certificate names it", "identity.go", "return errors.New(\"there is a certificate for it, which another key would not have\")", "", "TestRenewKeys"],
  ["a link in the program's files leads into the agent's", "identity.go", "if strings.HasPrefix(to, \"/\") {\n\t\t\tat = \".\"\n\t\t}", "", "TestHostKeys|TestRenewIDs"],
  ["the SSH server's own settings are not read", "identity.go", "!path.IsAbs(o.value) || !p.configured(o.value, 0, set)", "!path.IsAbs(o.value)", "TestHostKeys"],
  ["nobody says that an SSH server's keys were not found", "identity.go", "if len(all) == 0 {", "if false && len(all) == 0 {", "TestHostKeys"],
  ["the agent reads a page of virtax's that it does not know", "comeback.go", " || number.Uint32(b[8:]) != 1 {", " {", "TestSign"],
];

const dir = mkdtempSync(join(tmpdir(), "broken-"));
const go = (...given) => new Promise((done) => {
  let said = "";
  const child = spawn("go", ["test", ...given, "."], { cwd: agent, env: { ...process.env, CGO_ENABLED: "0" } });
  for (const from of [child.stdout, child.stderr]) from.on("data", (some) => (said += some));
  child.on("close", (code) => done({ code, said }));
});

/** What the tests say of the agent without this one. */
async function without([what, file, old, other, tests], i) {
  const text = readFileSync(join(agent, file), "utf8"), parts = text.split(old);
  if (parts.length !== 2) return `${what}: what is to be taken out is ${parts.length - 1} times in ${file}`;
  const changed = join(dir, `${i}.go`), overlay = join(dir, `${i}.json`);
  writeFileSync(changed, parts.join(other));
  writeFileSync(overlay, JSON.stringify({ Replace: { [join(agent, file)]: changed } }));
  const { code, said } = await go("-vet=off", "-overlay", overlay, "-run", tests);
  if (/\[build failed\]/.test(said)) return `${what}: it does not compile\n${said}`;
  if (code === 0) return `${what}: no test noticed`;
  console.log(`BROKEN noticed: ${what}`);
}

const whole = await go("-run", [...new Set(precautions.flatMap(([, , , , tests]) => tests.split("|")))].join("|"));
if (whole.code) { console.log(whole.said); process.exit(1); } // they must pass as it is
const left = precautions.entries(), missed = [];
await Promise.all(Array.from({ length: availableParallelism() }, async () => {
  for (const [i, one] of left) { const wrong = await without(one, i); if (wrong) missed.push(wrong); }
}));
for (const wrong of missed) console.log(`BROKEN MISSED ${wrong}`);
console.log(`BROKEN ${precautions.length - missed.length} of ${precautions.length} noticed`);
process.exit(missed.length ? 1 : 0);
