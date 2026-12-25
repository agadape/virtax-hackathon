// What a snapshot costs the source, and what copies do, with an agent that lets go by virtax's own sign.
import { GiB, MiB, connect } from "virtax";
import { fork, report, start, within } from "../cli/guard.js";
const [, , what, rounds = "6"] = process.argv;
const client = await connect(), network = await client.network.get(process.env.NET);
const devices = () => [client.machine.device.net({ name: "eth0", network })];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const say = (...a) => console.log("PROBE", `[${what}]`, ...a);
const app = `const {randomUUID,randomBytes}=require("crypto"),rows=[],gaps=[];let n=0,last=performance.now();
const big=+process.env.BIG?Buffer.alloc(+process.env.BIG,1):0;
setInterval(()=>{const t=performance.now(),g=t-last;last=t;const at=Date.now();if(g>25)gaps.push([at,Math.round(g)]);rows.push([n++,at,randomUUID(),Math.random(),randomBytes(8).toString("hex")]);if(rows.length>6000)rows.shift()},2);
require("http").createServer((q,a)=>a.end(JSON.stringify({rows,gaps}))).listen(8080)`;
const big = what.includes("big") ? 3.5 * 2 ** 30 : 0;
const ask = async (m) => JSON.parse(Buffer.from((await within(60, "ask", client.machine.exec(m, ["wget", "-qO-", "http://127.0.0.1:8080/"]))).output).toString());
const service = (config) => (what.startsWith("alone") ? [] : [{ service: "forkaudit", config }]);
const make = async (config = {}) => { const m = await start(client, { name: what, from: await client.image.oci("docker.io/library/node:26-alpine"), command: ["node", "-e", app], env: { BIG: String(big) }, devices: devices(), cpus: 2, memory: big ? GiB(5) : GiB(1), services: service(config) }); await sleep(big ? 15000 : 4000); return m; };
const drop = async (m) => { await client.machine.stop(m, { force: true, wait: true }).catch(() => {}); await client.machine.remove(m, { disks: "boot" }).catch(() => {}); };
const call = (m, method) => client.machine.service(m, "forkaudit").unary(`/forkaudit.Guard/${method}`, new Uint8Array());
const after = (told, heldAt) => told.rows.filter(([, at]) => at > heldAt);
const twice = (all) => { const seen = new Map(); let n = 0; all.forEach((rows, i) => rows.forEach((r) => r.slice(2).forEach((v) => { if (seen.has(v) && seen.get(v) !== i) n++; seen.set(v, i); }))); return n; };
let bad = 0;
if (!what.startsWith("die")) {
  const source = await make(what.startsWith("old") ? { old: true } : {});
  for (let i = 0; i < +rounds; i++) {
    const began = Date.now(), before = await ask(source);
    const point = await client.machine.capture(source, {}, { wait: true }), readyMs = Date.now() - began;
    const forks = []; for (let j = 0; j < (big ? 1 : 2); j++) forks.push(await start(client, { name: `${what} ${i} ${j}`, from: await client.image.point(point), devices: devices() }));
    if (what.startsWith("old")) await sleep(15000);
    await sleep(500);
    const told = []; for (const m of [source, ...forks]) told.push(await ask(m).catch((e) => ({ rows: [], gaps: [], error: String(e).slice(0, 100) })));
    const gap = told[0].gaps.filter(([at]) => at > before.rows.at(-1)[1]);
    if (what.startsWith("alone")) { say(`round ${i}: ready after ${readyMs} ms; gaps of the source ${JSON.stringify(gap)}`); for (const f of forks) await drop(f); continue; }
    const s = await report(client, source), copies = []; for (const f of forks) copies.push(await report(client, f));
    const rows = told.map((t) => after(t, s.heldAt)), copied = twice(rows);
    say(`round ${i}: ready after ${readyMs} ms; source ${s.state} because ${s.because}, held ${s.heldMs} ms (freeze ${s.freezeMs}, scan ${s.scanMs}, looks ${s.looks}), resumes ${s.resumes}; gaps ${JSON.stringify(gap)}; copies ${copies.map((c) => c.state)} resumes ${copies.map((c) => c.resumes)}; rows after ${rows.map((r) => r.length)}, copied ${copied} ${told.map((t) => t.error ?? "").join("")}`);
    if (copied || copies.some((c) => c.state !== "protected") || s.state !== "released") { bad++; say("BAD", JSON.stringify([s, ...copies])); }
    for (const f of forks) await drop(f);
    await client.point.remove(point).catch(() => {});
  }
} else {
  const source = await make(what === "die in the hook" ? { die: true } : {});
  if (what === "die before") call(source, "Die").catch(() => {}), await sleep(150);
  const taking = client.machine.capture(source, {}, { wait: true });
  if (what === "die while held") { await sleep(30); await call(source, "Die").catch((e) => say("died", String(e).slice(0, 80))); }
  const from = Date.now(), point = await taking;
  const forks = []; for (let j = 0; j < 2; j++) forks.push(await start(client, { name: `${what} ${j}`, from: await client.image.point(point), devices: devices() }));
  for (const wait of [4000, 20000]) {
    await sleep(wait);
    for (const [i, m] of [source, ...forks].entries()) say(`${i ? `copy ${i}` : "source"} after ${Date.now() - from} ms:`, JSON.stringify(await report(client, m).catch((e) => String(e))).slice(0, 700));
    const told = []; for (const m of [source, ...forks]) told.push(await within(8, "ask", ask(m)).catch((e) => ({ rows: [], gaps: [], error: "NO ANSWER" })));
    say("last rows", told.map((t) => (t.error ? t.error : `${t.rows.length} rows, the last ${Date.now() - t.rows.at(-1)[1]} ms ago, gaps ${JSON.stringify(t.gaps.slice(-3))}`)).join(" | "));
    if (!told[1].error && !told[2].error) {
      const same = new Set(told[1].rows.map((r) => r[2])), a = told[1].rows.map((r) => r[0]), common = told[2].rows.filter((r) => same.has(r[2])).at(-1);
      say(`the copies agree until row ${common?.[0]} made at ${common?.[1] - from} ms from the snapshot; their next: ${told.slice(1).map((t) => JSON.stringify(t.rows.find((r) => r[0] === (common?.[0] ?? 0) + 1)))}`);
      say("what each made after it was started, alike in both:", twice([told[1], told[2]].map((t) => t.rows.filter((r) => r[1] > from + 300))));
    }
  }
}
say(bad ? `${bad} BAD` : "done"); process.exit(0);
