// Finds the random values that copies of a machine have in common. It asks a
// program for values in a machine, in copies of it, and in a machine that was
// started afresh, and compares the answers.
import { GiB } from "virtax";
import { compare, values } from "./compare.js";
import { SERVICE, capture, fork, report, start } from "./guard.js";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/** Runs the whole comparison on real machines, with the agent in them or without. */
export async function check(client, { image, command, env = {}, ask, guarded, forks = 3, asks = 5, patience = 120_000 }) {
  const made = [];
  let point;
  const keep = async (machine) => { made.push(await machine); return machine; };
  const answer = async (machine) => {
    const { code, output, errors } = await client.machine.exec(machine, ["sh", "-c", ask], { timeout: 10 });
    if (code !== 0) throw new Error(`'${ask}' ended with ${code}: ${Buffer.from(errors)}`);
    return values(Buffer.from(output).toString());
  };
  const ready = async (machine) => {
    for (const give = Date.now() + patience; ; await sleep(500)) try { return await answer(machine); } catch (error) { if (Date.now() > give) throw error; }
  };
  const several = async (machine) => { const all = []; for (let i = 0; i < asks; i++) all.push(await answer(machine)); return all; };
  try {
    const from = await client.image.oci(image), services = guarded ? [{ service: SERVICE, config: {} }] : [];
    const boot = (name) => keep(start(client, { name, from, env, services, cpus: 2, memory: GiB(2), ...(command ? { command } : {}) }));
    const [source, afresh] = await Promise.all([boot("source"), boot("afresh")]);
    const before = [await ready(source), ...(await several(source))], fresh = [await ready(afresh), ...(await several(afresh))];
    point = guarded ? (await capture(client, source)).point : await client.machine.capture(source, {}, { wait: true });
    const copies = [];
    for (let i = 1; i <= forks; i++) copies.push(await keep(fork(client, point, { name: `copy ${i}` })));
    const agent = guarded ? await Promise.all(copies.map((m) => report(client, m))) : [];
    const refused = agent.find((r) => r.state === "refused");
    if (refused) return { state: "refused", refusals: refused.refusals ?? [], warnings: refused.warnings ?? [], values: {} };
    const after = [];
    for (const m of [source, ...copies]) after.push(await several(m));
    return { state: agent[0]?.state ?? "alone", warnings: agent[0]?.warnings ?? [], values: compare(before, after, fresh) };
  } finally {
    for (const m of made) {
      await client.machine.stop(m, { force: true, wait: true }).catch(() => {});
      await client.machine.remove(m, { disks: "boot" }).catch(() => {});
    }
    if (point) await client.point.remove(point).catch(() => {});
  }
}
