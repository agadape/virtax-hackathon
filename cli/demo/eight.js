// One program is copied into eight in the middle of its work, for eight tries from
// where it is. How many of them differ, with virtax alone and with forkaudit?
// usage: node demo/eight.js [<image of eight/story.Dockerfile>] [--rounds <n>]
//          how often to do the search, for one answer may be a lucky one
import { readFileSync } from "node:fs";
import { parseArgs } from "node:util";
import { GiB, connect } from "virtax";
import { fork, report, start, within } from "../guard.js";

const client = await connect(), sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const { values: { rounds }, positionals: [story] } = parseArgs({ allowPositionals: true, options: { rounds: { type: "string", default: "1" } } });
const COPIES = 8, mean = (all) => all.reduce((a, b) => a + b, 0) / all.length;
const programs = [
  {
    what: "A search for a short way through 120 towns", image: "docker.io/library/python:3.14-alpine", begun: 60, rounds: Number(rounds),
    command: ["sh", "-c", 'exec python -c "$PROGRAM"'], env: { PROGRAM: readFileSync(new URL("eight/tour.py", import.meta.url), "utf8") },
    result: (out) => out.trim().split("\n").at(-1),
  },
  ...(story ? [{ what: "A story that a language model writes", image: story, begun: 200, result: (out, had) => out.slice(had).trim(), told: true }] : []),
];
const read = async (machine) => Buffer.from((await client.machine.exec(machine, ["cat", "/tmp/out"])).output).toString();
const done = async (machine) => (await client.machine.exec(machine, ["test", "-e", "/tmp/done"])).code === 0;

async function eight({ image, command, env, begun, result }, guarded) {
  const made = [];
  let point;
  try {
    const services = guarded ? [{ service: "forkaudit", config: {} }] : [];
    const source = await start(client, { name: "source", from: await client.image.oci(image), services, cpus: 2, memory: GiB(2), ...(command ? { command, env } : {}) });
    made.push(source);
    await within(180, "to begin", (async () => { while ((await read(source).catch(() => "")).length < begun) await sleep(100); })());
    if (await done(source)) throw new Error("it was done before it could be copied");
    point = await client.machine.capture(source, {}, { wait: true });
    const copies = [];
    for (let i = 1; i <= COPIES; i++) copies.push(await fork(client, point, { name: `try ${i}` }));
    made.push(...copies);
    const states = guarded ? await Promise.all(copies.map(async (c) => (await report(client, c)).state)) : [];
    await within(400, "the tries", (async () => { for (const c of copies) while (!(await done(c))) await sleep(500); })());
    const outs = await Promise.all(copies.map(read));
    // All have in common what was written before, and it is no copy's own.
    let had = 0;
    while (outs.every((o) => had < o.length && o[had] === outs[0][had])) had++;
    if (had === outs[0].length) had = outs[0].indexOf(" ", begun) + 1;
    return { states: [...new Set(states)], before: outs[0].slice(0, had), results: outs.map((o) => result(o, had)) };
  } finally {
    for (const m of made) await client.machine.stop(m, { force: true, wait: true }).catch(() => {}), await client.machine.remove(m, { disks: "boot" }).catch(() => {});
    if (point) await client.point.remove(point).catch(() => {});
  }
}

let fine = true;
for (const program of programs) {
  console.log(`\n${program.what}, copied into ${COPIES} in the middle of its work`);
  const best = { false: [], true: [] };
  for (let round = 0; round < (program.rounds ?? 1); round++) for (const guarded of [false, true]) {
    const { states, before, results } = await eight(program, guarded), different = new Set(results).size;
    console.log(`\n  ${guarded ? `with forkaudit (${states})` : "virtax alone"}: ${different} different ${different === 1 ? "result" : "results"} from ${COPIES} copies`);
    if (program.told) {
      console.log(`    all: ... ${before.slice(-90).replace(/\s+/g, " ")}`);
      results.forEach((r, i) => console.log(`    ${i + 1}: ${r.slice(0, 110).replace(/\s+/g, " ")} ...`));
    } else {
      best[guarded].push(Math.min(...results));
      console.log(`    ${results.map((r) => Number(r).toFixed(3)).join("  ")}   the shortest: ${best[guarded].at(-1).toFixed(3)}`);
    }
    console.log(`JSON ${JSON.stringify({ what: program.what, guarded, states, before, results })}`);
    fine &&= different === (guarded ? COPIES : 1);
  }
  if (rounds > 1 && !program.told) console.log(`\n  the shortest of ${COPIES}, in the mean of ${rounds} rounds: ${mean(best.false).toFixed(3)} with virtax alone, ${mean(best.true).toFixed(3)} with forkaudit`);
}
process.exit(fine ? 0 : 1);
