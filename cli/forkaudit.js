#!/usr/bin/env node
import { connect } from "virtax";
import { capture, report } from "./guard.js";

const [command, machine, name] = process.argv.slice(2);
if (!machine || !["capture", "report"].includes(command)) {
  console.error("usage: forkaudit capture <machine> [name]\n       forkaudit report <machine>");
  process.exit(2);
}
const client = await connect();
if (command === "report") console.log(JSON.stringify(await report(client, machine), null, 2));
else {
  const taken = await capture(client, machine, name ? { name } : {});
  console.log(JSON.stringify({ point: taken.point.id, heldMs: taken.heldMs, source: taken.source }, null, 2));
  if (taken.source.refusals) process.exitCode = 1;
}
process.exit();
