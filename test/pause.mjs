// How long the program in a machine stands still while a snapshot of it is taken, as it
// sees that itself: with virtax alone, and with the agent.
import { GiB, connect } from "virtax";
import { report, start } from "../cli/guard.js";

const client = await connect(), network = await client.network.get(process.env.NET);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const devices = () => [client.machine.device.net({ name: "eth0", network })];
const run = async (m, command) => Buffer.from((await client.machine.exec(m, ["sh", "-c", command])).output).toString().trim();
// It has BIG bytes in use, looks at the clock every 2 ms, and writes down the longest gap.
const program = `const b = Buffer.alloc(Number(process.env.BIG), 7), fs = require("fs"); crypto.randomUUID(); Math.random();
let last = performance.now(), most = 0;
setInterval(() => { const now = performance.now(); if (now - last > most) { most = now - last; fs.writeFileSync("/tmp/most", most.toFixed(0)); } last = now; }, 2);
setTimeout(() => { most = 0; fs.writeFileSync("/tmp/most", "0"); fs.writeFileSync("/tmp/ready", "yes"); }, 3000);`;

const order = process.argv[2] === "agent" ? [true, false] : [false, true];
for (const gb of [0, 1, 2, 4]) for (const guarded of order) {
  const m = await start(client, {
    name: `pause ${gb}`, from: await client.image.oci("docker.io/library/node:24-alpine"), command: ["node", "-e", program], env: { BIG: String(gb * 2 ** 30) },
    devices: devices(), memory: GiB(gb + 1), services: guarded ? [{ service: "forkaudit", config: {} }] : [],
  });
  while ((await run(m, "cat /tmp/ready 2>/dev/null")) !== "yes") await sleep(500);
  await sleep(1500);
  const before = await run(m, "cat /tmp/most");
  await client.machine.capture(m, {}, { wait: true });
  await sleep(1500);
  const still = await run(m, "cat /tmp/most"), r = guarded ? await report(client, m) : null;
  console.log("RESULT", `${gb} GB ${guarded ? "with forkaudit" : "virtax alone  "} stood still for ${still} ms (before that never longer than ${before} ms)${r ? `, of them ${Math.round(r.scanMs)} ms to look through the memory` : ""}`);
  await client.machine.stop(m, { force: true, wait: true });
}
process.exit();
