#!/usr/bin/env node
import { parseArgs } from "node:util";
import { connect } from "virtax";
import { check } from "./check.js";
import { SERVICE, report } from "./guard.js";
import { subject } from "./programs.js";
import { table } from "./table.js";

const usage = `usage: forkaudit check <image>... [--ask <command>] [--command <command>] [--env NAME=value]... [--json]
         finds the random values that copies of a machine have in common, with and
         without the agent. A plain node, python, golang, ruby, php or bun image is
         given a program that uses every generator it has, and some programs that many
         people run are known, such as redis; for any other say what to ask it.
       forkaudit report <machine>...
         tells what the agent in each machine found and did, and ends with 1 if
         one of them is a copy that must not run`;

async function checkAll(client, images, options) {
  const guards = await client.guestService.get(SERVICE).then(() => true, () => false);
  const say = (line) => console.error(line);
  if (!guards) say(`This cluster has no guest service ${SERVICE}: only what happens without it is shown.`);
  let fine = true;
  for (const image of images) try {
    const about = subject(image, options), one = (guarded) => {
      say(`${image}: a machine, 3 forks of it and one started afresh, ${guarded ? "with" : "without"} the agent ...`);
      return check(client, { ...about, guarded });
    };
    const found = { image, alone: await one(false), ...(guards ? { guarded: await one(true) } : {}) };
    const names = Object.keys(found.alone.values), last = (found.guarded ?? found.alone).values;
    if (!names.length) throw new Error("nothing in its answers looks random");
    fine &&= names.every((name) => last[name]?.verdict === "own");
    console.log(options.json ? JSON.stringify(found) : `\n${table(found).join("\n")}\n`);
  } catch (error) {
    fine = false;
    say(`${image} was not checked: ${error.message}`);
  }
  return fine;
}

let given;
try {
  given = parseArgs({ allowPositionals: true, options: { ask: { type: "string" }, command: { type: "string" }, env: { type: "string", multiple: true }, json: { type: "boolean" } } });
} catch (error) { console.error(`${error.message}\n${usage}`); process.exit(2); }
const { values: options, positionals: [command, ...rest] } = given;
if (options.env) options.env = Object.fromEntries(options.env.map((e) => [e.split("=")[0], e.slice(e.indexOf("=") + 1)]));
if (!rest.length || !["check", "report"].includes(command)) { console.error(usage); process.exit(2); }

const client = await connect();
if (command === "check") process.exitCode = (await checkAll(client, rest, options)) ? 0 : 1;
if (command === "report") for (const machine of rest) {
  const told = await report(client, machine);
  console.log(JSON.stringify(rest.length > 1 ? { machine, ...told } : told, null, 2));
  if (["refused", "ended"].includes(told.state)) process.exitCode = 1;
}
process.exit();
