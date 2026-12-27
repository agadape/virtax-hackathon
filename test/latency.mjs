// The first values a program makes after it was copied: it writes "<time> <kind> <value>" all the time to /tmp/log.
import { GiB, connect } from "virtax";
import { fork, report, start } from "../cli/guard.js";
const [image, guarded] = [process.argv[2], process.argv[3] === "guarded"];
const client = await connect(), sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const text = async (m, c) => Buffer.from((await client.machine.exec(m, ["sh", "-c", c], { timeout: 60 })).output).toString();
const source = await start(client, { name: "s", from: await client.image.oci(image), services: guarded ? [{ service: "forkaudit", config: {} }] : [], cpus: 2, memory: GiB(2), command: ["sh", "-c", "exec java -cp / V log 2>/tmp/errors"] });
for (let i = 0; i < 60; i++) { if (Number(await text(source, "wc -l </tmp/log 2>/dev/null || echo 0")) > 5000) break; await sleep(500); }
const point = await client.machine.capture(source, {}, { wait: true });
const all = [source]; for (let i = 0; i < 3; i++) all.push(await fork(client, point, { name: `c${i}` }));
await sleep(1500);
if (guarded) console.log("RESULT", JSON.stringify(await report(client, all[1])).slice(0, 500));
const seen = new Map();
for (const [i, m] of all.entries()) for (const line of (await text(m, "tail -n 40000 /tmp/log")).split("\n")) { const [t, kind, v] = line.split(" "); if (!v) continue; const k = `${kind} ${v}`; if (!seen.has(k)) seen.set(k, new Map()); seen.get(k).set(i, Number(t)); }
const kinds = {}; // the same value at another time was made after the copy
for (const [k, by] of seen) { const kind = k.split(" ")[0], o = (kinds[kind] ??= { values: 0, copied: 0, span: 0 }); o.values++; if (by.size > 1 && new Set(by.values()).size > 1) o.copied++; }
console.log(`RESULT ${image} ${guarded ? "with" : "without"} the agent`, JSON.stringify(kinds)); console.log("RESULT errors", (await text(all[1], "head -c 300 /tmp/errors")));
process.exit(0);
