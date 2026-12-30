// Real machines, real forks. Every value a fork or its source makes after the
// snapshot must be its own, the program's data must be whole, and what the
// agent does not know must not run.
import { readFileSync } from "node:fs";
import { GiB, connect } from "virtax";
import { fork, report, start } from "../cli/guard.js";

const client = await connect();
const network = await client.network.get(process.env.NET);
const [nodeApp, keysApp, startApp, bytesApp, pyApp, pyKeys, disk] = ["app.js", "keys.js", "start.js", "bytes.js", "app.py", "keys.py", "disk.sh"].map((name) => readFileSync(new URL(name, import.meta.url), "utf8"));
const source = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
// The machine outlives the program, so that a program that died can be asked why.
const keep = (run) => ["sh", "-c", `${run} 2>/tmp/errors; echo "ended with $?" >>/tmp/errors; sleep 9999`];
const from = (image) => (image.includes("/") ? image : `docker.io/library/${image}`);
const node = (image, env = {}, first = "") => ({ image: from(image), command: keep(`${first}node -e "$SRC"`), env: { SRC: nodeApp, ...env } });
const python = (image, env = {}) => ({ image: from(image), command: keep('python -c "$SRC"'), env: { SRC: pyApp, ...env } });
const LATE = { LATE: "1" }; // the program makes its first random value after the snapshot
const STRANGER = "cp /bin/busybox /tmp/busybox-stranger; /tmp/busybox-stranger sleep 9999 & "; // a program the agent does not know
const AGAIN = { config: { strict: true, refused: "end" }, whenItEnds: "restart", states: ["ended"] };
// What a machine shows of itself: which each must have shown after the snapshot.
const SHOWN = { "machine-id": "session", "ssh-ed25519": "server", "ssh-rsa": "server", "ecdsa-sha2-nistp256": "server", login: "server" };
const ssh = (on) => ({ image: `${process.env.IP}:5000/ssh-${on}:1`, command: keep("sh /ssh.sh"), env: {}, states: ["protected", "partial"], shows: Object.entries(SHOWN).map(([what, who]) => `${who}.${what}`) });
const cases = [
  { name: "bytes26 without agent", ...node("node:26-alpine", { SRC: bytesApp }), agent: false, states: ["copied"] },
  ...[20, 22, 24, 26].map((v) => ({ name: `bytes${v}`, ...node(`node:${v}-alpine`, { SRC: bytesApp }), states: ["protected", "partial"] })),
  ...[["postgres", "postgres:18-alpine"], ["mysql", "mysql:8.4"]].map(([name, image]) => ({ name: `disk ${name}`, image: from(image), command: keep('sh -c "$SRC"'), env: { SRC: disk }, first: "main.", states: ["protected", "partial"] })),
  { name: "node26 without agent", ...node("node:26-alpine"), agent: false, states: ["copied"] },
  { name: "node26 late without agent", ...node("node:26-alpine", LATE), agent: false, states: ["copied"] },
  { name: "node26", ...node("node:26-alpine") },
  { name: "node26 late", ...node("node:26-alpine", LATE) },
  { name: "node26 busy", ...node("node:26-alpine", { BUSY: "1" }), states: ["protected", "partial"] },
  { name: "node26 keys", ...node("node:26-alpine", { SRC: keysApp }) },
  { name: "node26 starting", ...node("node:26-alpine", { SRC: startApp }) },
  { name: "node26 debian", ...node("node:26-slim") },
  { name: "node26 big buffer", ...node("node:26-alpine", { BIG: String(4 * 2 ** 30) }), memory: GiB(6) },
  // After a snapshot the memory is slow to read, and to look through it takes longer than virtax waits.
  { name: "node26 big buffer again", ...node("node:26-alpine", { BIG: String(4 * 2 ** 30) }), memory: GiB(6), cpus: 1, again: true },
  { name: "node26 big heap", ...node("node:26-alpine", { HEAP: "1000", NODE_OPTIONS: "--max-old-space-size=2500" }), memory: GiB(3) },
  { name: "node26 stranger", ...node("node:26-alpine", {}, STRANGER), states: ["partial"] },
  { name: "node26 stranger strict", ...node("node:26-alpine", {}, STRANGER), config: { strict: true }, states: ["refused"] },
  { name: "node24", ...node("node:24-alpine") },
  { name: "node24 late", ...node("node:24-alpine", LATE) },
  { name: "node24 starting", ...node("node:24-alpine", { SRC: startApp }) },
  { name: "node24 keys", ...node("node:24-alpine", { SRC: keysApp }) },
  { name: "node22", ...node("node:22-alpine") },
  { name: "node22 late", ...node("node:22-alpine", LATE) },
  { name: "node22 keys", ...node("node:22-alpine", { SRC: keysApp }) },
  { name: "node20", ...node("node:20-alpine") },
  { name: "node20 late", ...node("node:20-alpine", LATE) },
  { name: "node20 starting", ...node("node:20-alpine", { SRC: startApp }) },
  { name: "node20 keys", ...node("node:20-alpine", { SRC: keysApp }) },
  { name: "node20 long key", ...node("node:20-alpine", { SRC: keysApp, BITS: "16384" }), states: ["refused"] },
  { name: "node20 keys sync", ...node("node:20-alpine", { SRC: keysApp, SYNC: "1" }) },
  ...["alpine", "debian", "old"].map((on) => ({ name: `rust ${on}`, image: `${process.env.IP}:5000/rust-${on}:1`, command: keep("rust-random ticks"), env: {} })),
  ...["8-jre", "17-jre-alpine", "25-jre-alpine"].map((java) => ({ name: `java ${java}`, image: `${process.env.IP}:5000/java-${java}:1`, command: keep("java -cp / Random ticks"), env: {}, states: ["protected", "partial"], told: ["counts.nextLong", /one of Java's Random could be something else/] })),
  ...["8.0", "10.0-alpine"].map((net) => ({ name: `dotnet ${net}`, image: `${process.env.IP}:5000/dotnet-${net}:1`, command: keep("dotnet /app/random.dll ticks"), env: {}, states: ["partial"] })),
  ...["go-stripped", "go-cgo"].map((name) => ({ name, image: `${process.env.IP}:5000/${name}:1`, command: keep("go-random ticks"), env: {} })),
  { name: "cpp", image: `${process.env.IP}:5000/cpp:1`, command: keep("cpp-twister"), env: {}, states: ["protected", "partial"] },
  ...["ruby:3.4-alpine", "ruby:4.0-slim"].map((image) => ({ name: image.replace(":", ""), image: from(image), command: keep('ruby -e "$SRC"'), env: { SRC: source("random.rb") } })),
  ...[["php:8.1-cli"], ["php:8.2-cli"], ["php:8.5-cli-alpine", "partial"]].map(([image, state = "protected"]) => ({ name: image.replace(":", ""), image: from(image), command: keep('php -r "$SRC"'), env: { SRC: source("random.php") }, states: [state] })),
  { name: "numpy", image: `${process.env.IP}:5000/python-numpy:1`, command: keep('python -c "$SRC"'), env: { SRC: source("random_numpy.py") } },
  { name: "ruby keep", image: from("ruby:3.4-alpine"), command: keep('ruby -e "$SRC"'), env: { SRC: source("random.rb") }, config: { keep: ["mersenne-twister"] }, kept: ["rand", "own", "bytes", "shuffle"] },
  ...[["1.5.0-alpine", {}], ["1.5.0-debian", { KEYS: "1" }], ["1.5.0-slim", { ALONE: "1", KEYS: "1" }]].map(([tag, env]) => ({ name: `bun ${tag}`, image: `docker.io/oven/bun:${tag}`, command: keep('bun -e "$SRC"'), env: { SRC: source("bun.js"), ...env }, states: ["partial"], kept: ["Math.random"] })),
  ...[["160", "ghcr.io/puppeteer/puppeteer:latest", "/home/pptruser"], ["143", "mcr.microsoft.com/playwright:v1.57.0-noble", "/root"]].map(([version, image, HOME]) => ({ name: `chromium ${version}`, image, command: keep('node -e "$SRC"'), env: { SRC: source("chrome.js"), HOME, REST: "100" }, first: "page.", memory: GiB(3), states: ["partial"] })),
  { name: "python3.15", ...python("python:3.15-slim") },
  { name: "python3.14", ...python("python:3.14-alpine") },
  { name: "python3.14 late", ...python("python:3.14-alpine", LATE) },
  { name: "python3.14 keep", ...python("python:3.14-alpine"), config: { keep: ["python-random"] }, kept: ["random", "Random()"] },
  { name: "python3.14 cryptography", ...python(`${process.env.IP}:5000/python-cryptography:1`) },
  { name: "python3.14 keys", ...python("python:3.14-slim", { SRC: pyKeys }) },
  { name: "python3.14 cryptography keys", ...python(`${process.env.IP}:5000/python-cryptography:1`, { SRC: pyKeys }) },
  { name: "python3.14 gnutls idle", ...python(`${process.env.IP}:5000/python-gnutls:1`, { GNUTLS: "idle" }) },
  { name: "python3.14 gnutls used", ...python(`${process.env.IP}:5000/python-gnutls:1`, { GNUTLS: "used" }), states: ["refused"] },
  { name: "python3.12 openssl3.0", ...python("python:3.12-slim-bookworm") },
  { name: "python3.9 openssl1.1", ...python("python:3.9-slim-bullseye"), states: ["refused"] },
  { name: "python3.9 started again", ...python("python:3.9-slim-bullseye"), config: { refused: "end" }, whenItEnds: "restart", states: ["ended"] },
  // What the agent cannot repair is started anew in each copy, if its owner wants that.
  { name: "deno", image: "docker.io/denoland/deno:latest", command: keep('deno eval "$SRC"'), env: { SRC: source("deno.js") }, states: ["refused"] },
  { name: "deno started again", image: "docker.io/denoland/deno:latest", command: keep('deno eval "$SRC"'), env: { SRC: source("deno.js") }, ...AGAIN },
  { name: "bun 1.4.5 started again", image: "docker.io/oven/bun:1.4.5-alpine", command: keep('bun -e "$SRC"'), env: { SRC: source("bun.js") }, ...AGAIN },
  { name: "dotnet 10.0-alpine started again", image: `${process.env.IP}:5000/dotnet-10.0-alpine:1`, command: keep("dotnet /app/random.dll ticks"), env: {}, ...AGAIN },
  ...["debian", "alpine"].flatMap((on) => [
    { name: `ssh ${on} copied`, ...ssh(on), kept: Object.keys(SHOWN) },
    { name: `ssh ${on} identity`, ...ssh(on), config: { identity: true }, identity: { "machine-id": 1, "ssh-host-key": 3 } },
  ]),
];
const devices = () => [client.machine.device.net({ name: "eth0", network })];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const run = async (m, ...command) => Buffer.from((await client.machine.exec(m, command)).output).toString();
const common = (a, b) => { while (b) [a, b] = [b, a % b]; return a; }; // the greatest divisor of both
const lines = async (m) => (await run(m, "sh", "-c", "cat /tmp/ticks 2>/dev/null")).split("\n").slice(0, -1);

async function test(t, say, made) {
  const problems = [], late = Boolean(t.env.LATE), states = t.states ?? ["protected"];
  const source = await start(client, {
    name: t.name, from: await client.image.oci(t.image), command: t.command, env: t.env, devices: devices(),
    ...(t.memory ? { memory: t.memory } : {}), ...(t.cpus ? { cpus: t.cpus } : {}), ...(t.whenItEnds ? { whenItEnds: t.whenItEnds } : {}), services: t.agent === false ? [] : [{ service: "forkaudit", config: t.config ?? {} }],
  });
  made.push(source);
  await sleep(8000);
  // With much memory it takes a while to fill it, and only then the main thread begins.
  for (let i = 0; (t.memory || t.first) && i < 90 && !(await lines(source)).some((l) => l.startsWith(t.first ?? "main.")); i++) await sleep(1000);

  if (t.again) { await client.point.remove(await client.machine.capture(source, {}, { wait: true })); await sleep(5000); }
  const point = await client.machine.capture(source, {}, { wait: true });
  let heldAt = 0;
  if (t.agent !== false) {
    const r = await report(client, source);
    say("source", JSON.stringify(r));
    if (r.state !== "released" || r.because !== "the snapshot is taken") problems.push(`the source is ${r.state}, for ${r.because}`);
    heldAt = r.heldAt;
  }
  const forks = [];
  for (let i = 0; i < 3; i++) { const f = await fork(client, point, { name: `${t.name} ${i}`, devices: devices() }); forks.push(f); made.push(f); }
  if (t.again) for (const f of forks) for (let i = 0; i < 60 && (await report(client, f)).state === "held"; i++) await sleep(1000);
  const machines = [source, ...forks];
  if (late) for (const m of machines) await run(m, "touch", "/tmp/go");
  await sleep(4000);

  for (const [i, m] of machines.entries()) {
    const output = await run(m, "sh", "-c", "cat /tmp/errors; dmesg | grep -iE 'killed process|segfault|general protection|trap ' | tail -5");
    const [why, wrong] = [true, false].map((said) => output.split("\n").filter((l) => l && l.startsWith("forkaudit: this copy does not run: ") === said).join("\n"));
    if (wrong) problems.push(`the program in machine ${i}: ${wrong.slice(0, 1500)}`);
    if (Boolean(why) !== (i > 0 && states.includes("refused"))) problems.push(`machine ${i} says ${why || "nothing of why it does not run"}`);
  }
  if (t.shows) await sleep(6000); // to log in takes longer than to make a number
  const runs = [];
  for (const m of machines) runs.push(await lines(m));
  let same = 0;
  while (same < runs[0].length && runs.every((r) => r[same] === runs[0][same])) same++;
  // What each machine did after the snapshot begins with the first tick that began
  // after the agent had stopped the source. Without an agent nobody knows it.
  const news = runs.map((r) => {
    if (t.agent === false) return late ? 0 : Math.max(0, same - 400);
    const first = r.findIndex((l) => l.includes(".begins ") && Number(l.split(" ")[1]) > heldAt);
    return first < 0 ? r.length : first;
  });
  const told = [];
  if (t.agent !== false) for (const [i, f] of forks.entries()) {
    const r = told[i + 1] = await report(client, f);
    say(`fork ${i}`, JSON.stringify(r));
    if (!states.includes(r.state)) problems.push(`fork ${i} is ${r.state}`);
    if (JSON.stringify(r.identity) !== JSON.stringify(t.identity)) problems.push(`fork ${i} has made anew ${JSON.stringify(r.identity)}`);
  }

  // What was begun before the snapshot may have been made before it too.
  const tickOf = (label, tick) => `${label.split(".")[0]} ${tick}`;
  // Threads write in no order, so what another wrote first does not count, but the time does.
  const begun = new Set(t.agent === false ? [] : runs[0].map((l) => l.split(" ")).filter(([l, at], n) => l.endsWith(".begins") && (n < news[0] || Number(at) <= heldAt)).map(([l, , tick]) => tickOf(l, tick)));
  const kinds = {}, owners = new Map();
  let caught = 0;
  runs.forEach((r, i) => r.slice(news[i]).forEach((l) => {
    const [label, value, tick] = l.split(" "), kind = label.split(".").slice(1).join(".");
    if (kind === "begins" || kind === "made") return;
    if (kind === "data") { if (value !== "whole") problems.push(`${label} is broken in ${i}`); return; }
    const anew = i > 0 && states.includes("ended"); // and then it counts its ticks from 0 again
    if (!anew && begun.has(tickOf(label, tick))) { caught++; return; }
    const k = (kinds[label] ??= { kind, values: 0, copied: 0 }); k.values++;
    const key = `${kind} ${value}`;
    if (owners.has(key) && owners.get(key) !== i) k.copied++; else owners.set(key, i);
  }));
  const all = Object.entries(kinds), total = (of, from = all) => from.reduce((n, [, k]) => n + k[of], 0);
  say(`${total("values")} values from ${all.length} generators after the snapshot, ${total("copied")} copied; ${caught} being made at it left out; new lines per machine ${runs.map((r, i) => r.length - news[i])}`);
  if (total("copied")) say("copied from", all.filter(([, k]) => k.copied).map(([l, k]) => `${l}=${k.copied}/${k.values}`).join(" "));
  // Two keys that differ may still have a prime in common, and then both are broken.
  const keys = runs.map((r, i) => r.slice(news[i]).map((l) => l.split(" ")).filter(([l]) => l.endsWith(".rsaKey")).map(([, v]) => BigInt(`0x${v}`)));
  const pairs = keys.flatMap((mine, i) => keys.slice(i + 1).flatMap((others) => mine.flatMap((a) => others.filter((b) => a !== b).map((b) => [a, b]))));
  const broken = pairs.filter(([a, b]) => common(a, b) !== 1n).length;
  if (pairs.length) say(`${pairs.length} pairs of RSA keys, ${broken} with a prime in common`);
  if (broken) problems.push(`${broken} pairs of RSA keys break each other`);
  const kept = all.filter(([, k]) => t.kept?.includes(k.kind));
  let others = all.filter(([, k]) => !t.kept?.includes(k.kind));
  // What the agent left may be copied, but only if it said so, and only here and there.
  const left = all.filter(([label, k]) => t.told?.[0] === label && k.copied * 1000 < k.values && runs.every((_, i) => i === 0 || told[i]?.warnings?.some((w) => t.told[1].test(w))));
  if (total("copied", left)) say(`${total("copied", left)} copied values are of what the agent said that it left`);
  others = others.filter((one) => !left.includes(one));
  if ((total("copied", others) > 0) !== states.includes("copied")) problems.push(`${total("copied", others)} copied values`);
  if (t.kept && !total("copied", kept)) problems.push("what was to be kept was not");
  for (const label of t.shows ?? []) runs.forEach((r, i) => { if (!r.slice(news[i]).some((l) => l.startsWith(`${label} `))) problems.push(`machine ${i} did not show ${label}`); });
  runs.forEach((r, i) => {
    const ran = r.length > news[i], should = i === 0 || !states.includes("refused");
    if (ran !== should) problems.push(`machine ${i} ${ran ? "ran" : "did not run"}`);
  });
  return problems;
}

const only = process.argv[2]?.split(",").filter(Boolean) ?? [], again = Number(process.argv[3] ?? 1);
let failed = 0;
// Names of cases to run, and with a ! before them, not to run.
const not = only.filter((o) => o[0] === "!").map((o) => o.slice(1)), yes = only.filter((o) => o[0] !== "!");
const wanted = ({ name }) => (!yes.length || yes.some((o) => name.includes(o))) && !not.some((o) => name.includes(o));
for (const t of cases.filter(wanted).flatMap((t) => Array(again).fill(t))) {
  const say = (...a) => console.log("RESULT", `[${t.name}]`, ...a);
  const made = [];
  const problems = await test(t, say, made).catch((error) => [`${error.code ?? ""} ${error.stack ?? error}`]);
  if (problems.length) for (const m of made) {
    const { phase, wanted, waiting, calledOff, ended } = await client.machine.get(m).catch((e) => ({ phase: String(e) }));
    const log = await run(m, "dmesg").catch(String);
    say("machine", JSON.stringify({ phase, wanted, waiting, calledOff, ended }));
    say("log", log.split("\n").filter((l) => /forkaudit:|panic:|goroutine|\.go:|oom|killed/i.test(l)).slice(0, 40).join(" | "));
  }
  say(problems.length ? `FAIL ${problems.join("; ")}` : "PASS");
  failed += problems.length > 0;
  for (const m of made) await client.machine.stop(m, { force: true, wait: true }).catch(() => {});
}
console.log("RESULT", failed ? `${failed} cases failed` : "all cases passed");
process.exit(failed ? 1 : 0);
