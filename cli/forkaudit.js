#!/usr/bin/env node
import { parseArgs } from "node:util";
import { connect } from "virtax";
import { check } from "./check.js";
import { SERVICE, capture, report } from "./guard.js";
import { subject } from "./programs.js";

const usage = `usage: forkaudit check <image>... [--ask <command>] [--command <command>] [--json]
         finds the random values that copies of a machine have in common, with and
         without the agent. A plain node, python, golang or bun image is given a
         program that uses every generator it has; for any other say what to ask it.
       forkaudit capture <machine> [name]
         takes a point of a machine, and lets it go on once the snapshot is whole
       forkaudit report <machine>
         tells what the agent in a machine found and did`;

const words = { own: "its own", copied: "COPIED", shared: "from before the snapshot", refused: "does not run" };

async function checkAll(client, images, options) {
  const guards = await client.guestService.get(SERVICE).then(() => true, () => false);
  if (!guards && !options.json) console.error(`This cluster has no guest service ${SERVICE}: only what happens without it is shown.`);
  let fine = true;
  for (const image of images) {
    const about = subject(image, options);
    const alone = await check(client, { ...about, guarded: false });
    const guarded = guards ? await check(client, { ...about, guarded: true }) : undefined;
    fine &&= Object.values((guarded ?? alone).values).every((v) => v.verdict === "own") && guarded?.state !== "refused";
    if (options.json) { console.log(JSON.stringify({ image, alone, guarded })); continue; }
    const row = (...cells) => console.log(cells.map((c, i) => String(c ?? "").padEnd([28, 26, 0][i])).join("").trimEnd());
    row(`\n${image}`, " virtax alone", guards ? "with forkaudit" : "");
    for (const [name, { verdict }] of Object.entries(alone.values)) {
      row(`  ${name}`, words[verdict], guards && words[guarded.state === "refused" ? "refused" : guarded.values[name]?.verdict]);
    }
    for (const said of [...(guarded?.refusals ?? []), ...(guarded?.warnings ?? [])]) console.log(`  ! ${said}`);
  }
  return fine;
}

let given;
try {
  given = parseArgs({ allowPositionals: true, options: { ask: { type: "string" }, command: { type: "string" }, json: { type: "boolean" } } });
} catch (error) { console.error(`${error.message}\n${usage}`); process.exit(2); }
const { values: options, positionals: [command, ...rest] } = given;
if (!rest.length || !["check", "capture", "report"].includes(command)) { console.error(usage); process.exit(2); }

const client = await connect();
if (command === "check") process.exitCode = (await checkAll(client, rest, options)) ? 0 : 1;
if (command === "report") console.log(JSON.stringify(await report(client, rest[0]), null, 2));
if (command === "capture") {
  const taken = await capture(client, rest[0], rest[1] ? { name: rest[1] } : {});
  console.log(JSON.stringify({ point: taken.point.id, heldMs: taken.heldMs, source: taken.source }, null, 2));
  if (taken.source.refusals) process.exitCode = 1;
}
process.exit();
