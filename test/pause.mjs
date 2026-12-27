// How long the program in the source stands still for a snapshot, as it sees it itself.
import { GiB, connect } from "virtax";
import { fork, report, start } from "../cli/guard.js";
const client = await connect(), network = await client.network.get(process.env.NET);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const src = `const b = Buffer.alloc(Number(process.env.BIG), 7), fs = require("fs"); require("crypto").randomUUID(); Math.random();
let last = performance.now(), most = 0; setInterval(() => { const now = performance.now(); if (now - last > most) { most = now - last; fs.writeFileSync("/tmp/most", most.toFixed(0)); } last = now; }, 2);
setTimeout(() => { most = 0; fs.writeFileSync("/tmp/most", "0"); fs.writeFileSync("/tmp/ready", ""); }, 3000);`;
const run = async (m, c) => Buffer.from((await client.machine.exec(m, ["sh", "-c", c])).output).toString().trim();
const order = process.argv[2] === "1" ? ["alone", "machine", "copies"] : ["copies", "machine", "alone"];
for (const gb of [0, 1, 2, 4]) for (const how of order) {
  const guarded = how !== "alone";
  const m = await start(client, { name: `pause${gb}${how}`, from: await client.image.oci("docker.io/library/node:24-alpine"), command: ["node", "-e", src], env: { BIG: String(gb * 2 ** 30) },
    devices: [client.machine.device.net({ name: "eth0", network })], memory: GiB(gb + 1), services: guarded ? [{ service: "forkaudit", config: how === "copies" ? { look: "copies" } : {} }] : [] });
  while ((await run(m, "ls /tmp/ready 2>/dev/null")) === "") await sleep(500);
  await sleep(1500);
  const before = await run(m, "cat /tmp/most"), t = Date.now();
  const point = await client.machine.capture(m, {}, { wait: true });
  const saved = Date.now() - t;
  await sleep(1500);
  const r = guarded ? await report(client, m) : {};
  console.log(`RESULT ${gb} GB ${how} stood still ${await run(m, "cat /tmp/most")} ms (before ${before}), saved after ${saved} ms; scan ${r.scanMs ?? "-"} held ${r.heldMs ?? "-"}`);
  if (guarded) {
    const began = Date.now(), copy = await fork(client, point, { name: "copy", devices: [client.machine.device.net({ name: "eth0", network })] });
    let c; do { await sleep(200); c = await report(client, copy); } while (c.state === "held");
    console.log(`RESULT ${gb} GB ${how} copy ${c.state} after ${Date.now() - began} ms; scan ${c.scanMs} repair ${c.repairMs} ahead ${r.aheadMs ?? "-"} freeze ${r.freezeMs} ${JSON.stringify(c.found)} ${(c.refusals ?? []).join("; ")} ${(c.warnings ?? []).join("; ")}`);
    await client.machine.stop(copy, { force: true, wait: true });
  }
  await client.machine.stop(m, { force: true, wait: true });
}
process.exit();
