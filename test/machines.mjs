// Real machines, real forks. Every value a fork or its source makes after the
// snapshot must be its own, the program's data must be whole, and what the
// agent does not know must not run.
import { readFileSync } from "node:fs";
import { GiB, connect } from "virtax";
import { capture, fork, report, start } from "../cli/guard.js";

const client = await connect();
const network = await client.network.get(process.env.NET);
const nodeApp = readFileSync(new URL("app.js", import.meta.url), "utf8"), pyApp = readFileSync(new URL("app.py", import.meta.url), "utf8");
// The machine outlives the program, so that a program that died can be asked why.
const keep = (run) => ["sh", "-c", `${run} 2>/tmp/errors; echo "ended with $?" >>/tmp/errors; sleep 9999`];
const node = (tag, more = {}) => ({ image: `docker.io/library/node:${tag}`, command: keep('node -e "$SRC"'), env: { SRC: nodeApp, ...more } });
const python = (tag) => ({ image: `docker.io/library/python:${tag}`, command: keep('python -c "$SRC"'), env: { SRC: pyApp } });
const cases = [
  { name: "node22 without agent", ...node("22-alpine"), agent: false, expect: "copied" },
  { name: "node20", ...node("20-alpine") },
  { name: "node22", ...node("22-alpine") },
  { name: "node24", ...node("24-alpine") },
  { name: "node22 debian", ...node("22-slim") },
  { name: "node22 1GiB", ...node("22-alpine", { BIG: String(1 << 30) }), memory: GiB(3) },
  { name: "python3.12", ...python("3.12-alpine") },
  { name: "python3.12 openssl3.0", ...python("3.12-slim-bookworm") },
  { name: "openssl1.1", ...python("3.9-slim-bullseye"), expect: "refused" },
];
const devices = () => [client.machine.device.net({ name: "eth0", network })];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const lines = async (m) => {
  const ran = await client.machine.exec(m, ["cat", "/tmp/ticks"]);
  return Buffer.from(ran.output).toString().split("\n").slice(0, -1);
};
const only = process.argv[2], again = Number(process.argv[3] ?? 1);
let failed = 0;
for (const t of cases.filter((t) => !only || only.split(",").some((o) => t.name.includes(o))).flatMap((t) => Array(again).fill(t))) {
  const say = (...a) => console.log("RESULT", `[${t.name}]`, ...a);
  const problems = [], made = [];
  try {
    const source = await start(client, {
      name: t.name, from: await client.image.oci(t.image), command: t.command, env: t.env, devices: devices(),
      ...(t.memory ? { memory: t.memory } : {}), services: t.agent === false ? [] : [{ service: "forkaudit", config: {} }],
    });
    made.push(source);
    await sleep(8000);
    let before = [], point, heldMs = 0;
    const count = async () => { before = await lines(source); };
    if (t.agent === false) { point = await client.machine.capture(source, {}, { wait: true }); }
    else {
      const taken = await capture(client, source, {}, count);
      ({ point, heldMs } = taken);
      say("source", JSON.stringify({ heldMs, ...taken.source }));
    }
    const forks = [];
    for (let i = 0; i < 3; i++) { const f = await fork(client, point, { name: `${t.name} ${i}`, devices: devices() }); forks.push(f); made.push(f); }
    await sleep(4000);
    const runs = [];
    for (const [i, m] of [source, ...forks].entries()) {
      const { output } = await client.machine.exec(m, ["sh", "-c", "cat /tmp/errors; dmesg | grep -iE 'killed process|segfault|general protection|trap ' | tail -5"]);
      if (output.length) problems.push(`the program in machine ${i}: ${Buffer.from(output).toString().slice(0, 1500)}`);
    }
    for (const m of [source, ...forks]) runs.push(await lines(m));
    if (t.agent === false) { let n = 0; while (runs.every((r) => r[n] === runs[0][n] && n < r.length)) n++; before = { length: Math.max(0, n - 400) }; }
    else for (const [i, f] of forks.entries()) {
      const r = await report(client, f);
      say(`fork ${i}`, JSON.stringify(r));
      if (r.state !== (t.expect ?? "protected")) problems.push(`fork ${i} is ${r.state}`);
    }
    const kinds = {}, owners = new Map();
    runs.forEach((run, i) => run.slice(before.length).forEach((l) => {
      const [label, value] = l.split(" "), kind = label.split(".").slice(1).join(".");
      if (kind === "data") { if (value !== "whole") problems.push(`${label} is broken in ${i}`); return; }
      const k = (kinds[label] ??= { values: 0, copied: 0 }); k.values++;
      const key = kind + value; if (owners.has(key) && owners.get(key) !== i) k.copied++; else owners.set(key, i);
    }));
    const copied = Object.values(kinds).reduce((n, k) => n + k.copied, 0), values = Object.values(kinds).reduce((n, k) => n + k.values, 0);
    say(`${values} values from ${Object.keys(kinds).length} generators after the snapshot, ${copied} copied; new lines per machine ${runs.map((r) => r.length - before.length)}`);
    if (copied) say("copied from", Object.entries(kinds).filter(([, k]) => k.copied).map(([l, k]) => `${l}=${k.copied}/${k.values}`).join(" "));
    if ((copied > 0) !== (t.expect === "copied")) problems.push(`${copied} copied values`);
    runs.forEach((r, i) => {
      const ran = r.length > before.length, should = i === 0 || t.expect !== "refused";
      if (ran !== should) problems.push(`machine ${i} ${ran ? "ran" : "did not run"}`);
    });
  } catch (error) { problems.push(`${error.code ?? ""} ${error.stack ?? error}`); }
  if (problems.length) for (const m of made.slice(0, 2)) {
    const ran = await client.machine.exec(m, ["dmesg"]).catch((e) => ({ output: String(e) }));
    say("log", Buffer.from(ran.output).toString().split("\n").filter((l) => /forkaudit:|panic:|goroutine|\.go:|oom|killed/i.test(l)).slice(0, 40).join(" | "));
  }
  say(problems.length ? `FAIL ${problems.join("; ")}` : "PASS");
  failed += problems.length > 0;
  for (const m of made) await client.machine.stop(m, { force: true, wait: true }).catch(() => {});
}
console.log("RESULT", failed ? `${failed} cases failed` : "all cases passed");
process.exit(failed ? 1 : 0);
