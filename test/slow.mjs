// How long each answer takes, with the agent and without, and what the machine does when it is long.
import { GiB, connect } from "virtax";
import { subject } from "../cli/programs.js";
import { fork, report, start } from "../cli/guard.js";
const image = process.argv[2], until = Date.now() + Number(process.argv[3]) * 1000;
const client = await connect(), sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const s = subject(image);
const look = `echo "load $(cat /proc/loadavg) up $(cat /proc/uptime)"; grep -E 'MemFree|^Cached|Dirty|Writeback:' /proc/meminfo | tr '\\n' ' '; echo; cat /proc/pressure/cpu /proc/pressure/io /proc/pressure/memory 2>/dev/null; for p in /proc/[0-9]*; do [ -r $p/cmdline ] || continue; c=$(tr '\\0' ' ' <$p/cmdline | cut -c1-60); [ -n "$c" ] && for t in $p/task/*; do echo "$c | $(basename $t) $(sed -n 's/^State:.//p' $t/status) $(cat $t/wchan 2>/dev/null) $(cut -d' ' -f1 $t/syscall 2>/dev/null) cpu $(cut -d' ' -f14,15 $t/stat)"; done; done; dmesg | tail -5`;
const times = {};
async function ask(m, where) {
  const began = Date.now(); let done = false;
  const watch = (async () => { for (const at of [4000, 12000]) { await sleep(at - (Date.now() - began)); if (done) return; const r = await client.machine.exec(m, ["sh", "-c", look], { timeout: 20 }).catch((e) => ({ output: Buffer.from(String(e)) })); console.log(`RESULT LONG ${where} after ${at} ms\n` + Buffer.from(r.output).toString().split("\n").map((l) => "LOOK " + l).join("\n")); } })();
  const r = await client.machine.exec(m, ["sh", "-c", s.ask], { timeout: 60 }).catch((e) => ({ code: String(e), output: "", errors: "" }));
  done = true; const ms = Date.now() - began; void watch;
  if (r.code !== 0) { console.log("RESULT failed", where, r.code, ms, Buffer.from(r.errors).toString().slice(0, 200)); return false; }
  (times[where] ??= []).push(ms); return true;
}
for (let round = 0; Date.now() < until; round++) {
  const guarded = (round + Number(process.argv[4])) % 2 === 0, how = guarded ? "agent" : "alone", made = [];
  try {
    const source = await start(client, { name: "s", from: await client.image.oci(s.image), env: s.env, command: s.command, services: guarded ? [{ service: "forkaudit", config: {} }] : [], cpus: 2, memory: GiB(2) }); made.push(source);
    for (let i = 0; i < 200; i++) { const r = await client.machine.exec(source, ["sh", "-c", s.ask], { timeout: 60 }).catch(() => ({ code: 1 })); if (r.code === 0) break; await sleep(500); }
    for (let i = 0; i < 5; i++) await ask(source, `${how} before`);
    const point = await client.machine.capture(source, {}, { wait: true });
    const copies = []; for (let i = 0; i < 3; i++) { const c = await fork(client, point, { name: `c${i}` }); copies.push(c); made.push(c); }
    if (guarded) console.log("RESULT round", round, JSON.stringify((await Promise.all(copies.map((m) => report(client, m)))).map((r) => [r.state, r.looks, r.freezeMs, r.repairMs, r.refusals])));
    for (const [n, m] of [["source", source], ["copy 0", copies[0]], ["copy 1", copies[1]], ["copy 2", copies[2]]]) for (let i = 0; i < 5; i++) await ask(m, `${how} ${n} ${i ? "later" : "first"}`);
  } catch (e) { console.log("RESULT error", how, String(e.stack ?? e).slice(0, 400)); }
  for (const m of made) await client.machine.stop(m, { force: true, wait: true }).catch(() => {});
}
console.log("RESULT ALL", JSON.stringify(times));
for (const [where, all] of Object.entries(times)) { all.sort((a, b) => a - b); console.log("RESULT", where.padEnd(24), `n ${all.length} middle ${all[all.length >> 1]} ms, longest ${all.slice(-4).join(" ")}`); }
process.exit(0);
