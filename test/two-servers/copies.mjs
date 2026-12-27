// Copies that start on another server than the one the snapshot was taken on, and
// machines that move between the two. For a cluster of the two workers in cluster.toml:
//   ln -s ../cli/node_modules test/node_modules; node test/two-servers/copies.mjs redis:8-alpine
import { execFileSync } from "node:child_process";
import { GiB, connect } from "virtax";
import { fork, report, start } from "../../cli/guard.js";
import { popular } from "../../cli/popular.js";
const [A, B] = ["worker-0", "worker-1"], sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const client = await connect(); let bad = 0;
const node = { image: /node:/, command: `exec node -e 'require("http").createServer((q, a) => a.end(JSON.stringify({ uuid: crypto.randomUUID(), bytes: crypto.randomBytes(16).toString("hex"), math: Math.random() }))).listen(3000)'`, ask: "wget -qO- 127.0.0.1:3000" };
for (const image of process.argv.slice(2)) {
  const p = [node, ...popular].find((x) => x.image.test(image));
  const ask = async (m) => { const { code, output, errors } = await client.machine.exec(m, ["sh", "-c", p.ask], { timeout: 40 }); if (code) throw new Error(Buffer.from(errors).toString()); return Buffer.from(output).toString().trim(); };
  const ready = async (m) => { for (let i = 0; ; i++) try { return await ask(m); } catch (e) { if (i > 120) throw e; await sleep(500); } };
  const where = async (m) => (await client.machine.get(m)).on;
  // every field of an answer on its own, so that one copied value is seen among others that are not
  const fields = (text, at = "") => { const go = (v, k) => (v && typeof v === "object" ? Object.entries(v).flatMap(([n, w]) => go(w, `${k}/${n}`)) : [`${k}=${v}`]); return go(JSON.parse(text), at); };
  const shared = (answers) => { const by = new Map(); answers.forEach((list, who) => list.flatMap((t) => fields(t)).forEach((f) => by.set(f, (by.get(f) ?? new Set()).add(who)))); return [...by].filter(([, s]) => s.size > 1).map(([f]) => f.split("=")[0]); };
  for (const guarded of [false, true]) {
    const made = [], keep = async (m) => { made.push(await m); return made.at(-1); };
    const tell = (what, same, more = "") => { const wrong = guarded ? same.length > 0 : same.length === 0; bad += wrong; console.log(`${wrong ? "WRONG" : "ok   "} ${image} ${guarded ? "with forkaudit" : "virtax alone  "} ${what}: ${same.length ? `${same.length} values COPIED (${[...new Set(same)].join(", ")})` : "all their own"} ${more}`); };
    try {
      const source = await keep(start(client, { name: "source", on: A, from: await client.image.oci(`docker.io/library/${image}`), env: p.env ?? {}, cpus: 2, memory: GiB(1), services: guarded ? [{ service: "forkaudit", config: {} }] : [], ...(p.command ? { command: ["sh", "-c", p.command] } : {}) }));
      await ready(source); for (let i = 0; i < 3; i++) await ask(source);
      const round = async (what, from, to) => {
        const point = await client.machine.capture(from, {}, { wait: true }), copies = [], began = Date.now(), took = [];
        for (const on of to) { const t = Date.now(); copies.push(await keep(fork(client, point, { name: `on ${on}`, on }))); took.push(Date.now() - t); }
        const answers = []; for (const m of [from, ...copies]) { const list = []; for (let i = 0; i < 4; i++) list.push(await ready(m)); answers.push(list); }
        const states = guarded ? await Promise.all(copies.map(async (m) => (await report(client, m)).state)) : [];
        tell(`${what}: snapshot on ${await where(from)}, copies on ${(await Promise.all(copies.map(where))).join(" and ")}`, shared(answers), `[started in ${took.join(", ")} ms] ${states.join(" ")}`);
        for (const m of copies) await client.machine.stop(m, { force: true, wait: true }).catch(() => {});
      };
      await round("copies on both", source, [A, B, B]);
      if (!guarded) continue;
      await client.machine.move(source, { to: B, wait: true });
      await ready(source); console.log(`      ${image} moved to ${await where(source)} while it ran, and answers`);
      await round("after the move", source, [A, B]);
      await client.machine.hibernate(source, { wait: true }); execFileSync("vx", ["node", "exclude", B]); try { await client.machine.wake(source, { wait: true }); } finally { execFileSync("vx", ["node", "include", B]); }
      await ready(source); console.log(`      ${image} slept, woke on ${await where(source)}, and answers`);
      await round("after its sleep", source, [B, A]);
    } catch (e) { bad++; console.log("WRONG", image, guarded, e.message?.slice(0, 600) ?? e); } finally { for (const m of made) await client.machine.stop(m, { force: true, wait: true }).catch(() => {}); }
  }
}
console.log(bad ? `ENDED: ${bad} wrong` : "ENDED: all as expected"); process.exit(bad ? 1 : 0);
