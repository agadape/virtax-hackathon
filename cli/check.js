// Finds the random values that copies of a machine have in common. It asks a
// program for values in a machine, in copies of it, and in a machine that was
// started afresh, and compares the answers.
import { GiB } from "virtax";
import { compare, values } from "./compare.js";
import { SERVICE, fork, report, start, within } from "./guard.js";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
// How many seconds an answer may take. A big program can be slow for a while after a
// snapshot, in the copies and in the machine itself, with the agent and without:
// Directus once took twelve.
const LONG = 40;

/** Keeps the last lines of a machine's program: once that ends, virtax stops the machine and tells them no more. */
async function listen(client, machine, signal, lines) {
  try {
    for await (const { line } of client.machine.logs(machine, { follow: true, signal })) if (lines.push(line) > 12) lines.shift();
  } catch { /* the machine is gone */ }
}

/** All that was answered, so that anyone can compare it again. */
const told = (before, after, fresh) => {
  const [source, ...copies] = after.map((answers) => answers.map(Object.fromEntries)), plain = (answers) => answers.map(Object.fromEntries);
  return { before: plain(before), source: source ?? [], copies, afresh: plain(fresh) };
};

/** Runs the whole comparison on real machines, with the agent in them or without. `ask` is a command, or answers itself with the values of a machine. */
export async function check(client, { image, command, env = {}, ask, guarded, restart, forks = 3, asks = 5, patience = 120_000 }) {
  const made = [], from = [], said = new Map(), done = new AbortController();
  let point;
  const keep = async (machine) => { made.push(await machine); return machine; };
  const answer = async (machine) => {
    if (typeof ask === "function") return within(LONG + 20, "to ask its ports", ask(machine));
    const began = Date.now();
    const { code, output, errors } = await within(LONG + 20, `'${ask}'`, client.machine.exec(machine, ["sh", "-c", ask], { timeout: LONG }));
    if (code !== 0) throw new Error(Date.now() - began < LONG * 1000 ? `'${ask}' ended with ${code}: ${Buffer.from(errors)}` : `'${ask}' had no answer after ${LONG} seconds`);
    return values(Buffer.from(output).toString());
  };
  const last = (machine) => (said.get(machine.id)?.length ? ` It said last:\n  ${said.get(machine.id).join("\n  ")}` : " It said nothing.");
  /** Throws if the program of this machine is not there any more. */
  const lives = async (machine) => {
    const { phase, name } = await client.machine.get(machine);
    if (phase !== "running") throw new Error(`the machine '${name}' is ${phase}, for its program ended.${last(machine)}`);
  };
  const ready = async (machine) => {
    for (const give = Date.now() + patience; ; await sleep(500)) try { return await answer(machine); } catch (error) {
      await lives(machine);
      if (Date.now() < give) continue;
      const other = typeof ask === "string" && /\blocalhost\b/.test(ask) ? " In some images localhost is only ::1, so try 127.0.0.1." : "";
      throw new Error(`${error.message.trim()}, for ${patience / 1000} seconds.${other} The program runs.${last(machine)}`);
    }
  };
  // Some programs refuse to answer while they are busy, as Directus does on a small computer.
  const again = async (machine) => {
    for (const give = Date.now() + LONG * 1000; ; await sleep(1000)) try { return await answer(machine); } catch (error) { 
      await lives(machine);
      if (Date.now() > give) throw new Error(`the machine '${(await client.machine.get(machine)).name}': ${error.message.trim()}.${last(machine)}`);
    }
  };
  const several = async (machine) => { const all = []; for (let i = 0; i < asks; i++) all.push(await again(machine)); return all; };
  try {
    const services = guarded ? [{ service: SERVICE, config: restart ? { strict: true, refused: "end" } : {} }] : [];
    // Each has a disk of its own. They are made one after the other: two made of one
    // image at the same time can spoil it in virtax, and then no machine starts from it.
    while (from.length < 2) from.push(await within(300, "to make a disk of the image", client.image.oci(image)));
    const boot = (name, i) => keep(within(120, "to start a machine", start(client, { name, from: from[i], env, services, cpus: 2, memory: GiB(2), ...(command ? { command } : {}), ...(restart ? { whenItEnds: "restart" } : {}) })));
    const booted = await Promise.allSettled(["source", "afresh"].map(boot)), failed = booted.find((b) => b.reason);
    if (failed) throw failed.reason; // only now is every machine known that has to go again
    const [source, afresh] = booted.map((b) => b.value);
    for (const machine of [source, afresh]) { said.set(machine.id, []); listen(client, machine, done.signal, said.get(machine.id)); }
    const before = [await ready(source), ...(await several(source))], fresh = [await ready(afresh), ...(await several(afresh))];
    point = await within(120, "to capture the machine", client.machine.capture(source, {}, { wait: true }));
    const copies = [];
    for (let i = 1; i <= forks; i++) {
      const copy = await keep(within(120, "to start a copy", fork(client, point, { name: `copy ${i}` })));
      copies.push(copy); said.set(copy.id, []); listen(client, copy, done.signal, said.get(copy.id));
    }
    // Where there is much memory, the agent goes on looking through it in the copy.
    const settled = async (m) => { for (;; await sleep(500)) { const told = await report(client, m); if (told.state !== "held") return told; } };
    const agent = guarded ? await within(120, "the agent's work", Promise.all(copies.map(settled))) : [];
    const refused = agent.find((r) => r.state === "refused" || (r.state === "ended" && !restart)), anew = agent.some((r) => r.state === "ended");
    if (refused) return { state: "refused", refusals: refused.refusals ?? [], warnings: refused.warnings ?? [], values: {}, answers: told(before, [], fresh) };
    const after = [];
    if (anew) await Promise.all(copies.map(ready)); // the program begins again there
    for (const m of [source, ...copies]) after.push(await several(m));
    return { state: anew ? "ended" : agent[0]?.state ?? "alone", warnings: anew ? [] : agent[0]?.warnings ?? [], values: compare(before, after, fresh), answers: told(before, after, fresh) };
  } catch (error) {
    for (const machine of made) if ((await client.machine.get(machine).catch(() => ({}))).phase === "stopped") await lives(machine); // then that is why
    throw error;
  } finally {
    done.abort();
    const drop = (promise) => within(60, "to remove it", promise).catch(() => {});
    for (const { disk } of from) made.push(...(await client.machine.list({ disk }).catch(() => []))); // also what never started
    for (const m of new Set(made.map(({ id }) => id))) {
      await drop(client.machine.stop(m, { force: true, wait: true }));
      await drop(client.machine.remove(m, { disks: "boot" }));
    }
    if (point) await drop(client.point.remove(point));
  }
}
