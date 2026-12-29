// All of it at once: a password that opens the other copy's Redis, then the
// values that copies of some programs have in common, and what is left of that
// with the agent. It ends with 0 only if nothing is left.
import { connect } from "virtax";
import { check } from "../check.js";
import { subject } from "../programs.js";
import { table } from "../table.js";
import { redis } from "./redis.js";

// A runtime, a database, a web server, an application with logins, and one whose
// generators the agent does not know: copies of that must not run.
const images = ["node:26-alpine", "postgres:18-alpine", "nginx:alpine", "directus/directus:11", "oven/bun:1.4.5-alpine"];
const began = Date.now(), wrong = [], stopped = [];
const client = await connect();
const copied = (found) => Object.values(found.values).filter(({ verdict }) => verdict === "copied").length;
// Docker's Hub sometimes refuses a download, which says nothing of the program.
const twice = async (run) => { try { return await run(); } catch (error) { console.log(`  once more, for ${error.message}`); return run(); } };

console.log("1. Two copies of one Redis, and a password for each");
if (!(await twice(() => redis(client)))) wrong.push("the two copies of Redis");

console.log("\n2. What copies of five programs give\n");
let values = 0, alike = 0, left = 0;
for (const image of images) try {
  const alone = await twice(() => check(client, { ...subject(image), guarded: false }));
  const guarded = await twice(() => check(client, { ...subject(image), guarded: true }));
  console.log(`${table({ image, alone, guarded }).join("\n")}\n`);
  values += Object.keys(alone.values).length;
  alike += copied(alone);
  left += copied(guarded);
  if (guarded.state === "refused") stopped.push(image);
  if (!copied(alone) || copied(guarded)) wrong.push(image);
} catch (error) {
  wrong.push(`${image} (${error.message})`);
}

const minutes = ((Date.now() - began) / 60000).toFixed(1);
console.log(`With virtax alone ${alike} of ${values} random values came out the same in copies of a machine, and with forkaudit ${left}.`);
if (stopped.length) console.log(`Copies of ${stopped.join(", ")} did not run with it: the agent does not know the generators there, and says so.`);
console.log(wrong.length ? `NOT PROVEN: ${wrong.join("; ")}` : `PROVEN in ${minutes} minutes`);
process.exit(wrong.length ? 1 : 0);
