// The agent ends at a bad moment: nothing may stay held but copies, and no copy may run with copied values.
import { GiB, connect } from "virtax";
import { fork, report, start, within } from "../cli/guard.js";
const [, , what] = process.argv, client = await connect(), network = await client.network.get(process.env.NET);
const devices = () => [client.machine.device.net({ name: "eth0", network })], sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const say = (...a) => console.log("PROBE", `[${what}]`, ...a);
const app = `const {randomUUID}=require("crypto");setInterval(()=>require("fs").appendFileSync("/tmp/t",Date.now()+" "+randomUUID()+"\\n"),5)`;
const call = (m, method) => client.machine.service(m, "forkaudit").unary(`/forkaudit.Guard/${method}`, new Uint8Array());
const lines = async (m) => Buffer.from((await within(20, "ask", client.machine.exec(m, ["cat", "/tmp/t"]))).output).toString().trim().split("\n");
const config = { "in the hook": { refused: "die" }, "ends what is refused": { refused: "end" } }[what] ?? {};
const source = await start(client, { name: what, from: await client.image.oci("docker.io/library/node:26-alpine"), command: ["sh", "-c", `${what === "ends what is refused" ? "exec " : ""}node -e '${app}'; echo "ended with $?" >>/tmp/ended; sleep 9999`], devices: devices(), cpus: 2, memory: GiB(1), services: [{ service: "forkaudit", config }] });
await sleep(5000);
let died = Date.now();
if (what === "before" || what.startsWith("ends")) { call(source, "Die").catch(() => {}); await sleep(120); }
if (what === "long before") { call(source, "Die").catch(() => {}); await sleep(3000); say("again", JSON.stringify(await report(client, source))); }
const from = Date.now(), taking = client.machine.capture(source, {}, { wait: true });
if (what === "while held") { await sleep(30); await call(source, "Die").catch((e) => say("died", String(e).slice(0, 80))); }
const point = await taking; say(`captured after ${Date.now() - from} ms`);
const made = [source]; for (let j = 0; j < 2; j++) made.push(await start(client, { name: `${what} ${j}`, from: await client.image.point(point), devices: devices() }));
await sleep(6000);
const all = [];
for (const [i, m] of made.entries()) {
  say(i ? `copy ${i}` : "source", JSON.stringify(await report(client, m).catch((e) => String(e))));
  const { phase, ended } = await client.machine.get(m), last = phase === "running" ? await lines(m).catch((e) => [String(e)]) : [];
  all.push(last); say(`  ${phase} ${JSON.stringify(ended ?? "")}, ${last.length} lines, the last ${Date.now() - Number(last.at(-1)?.split(" ")[0])} ms ago`);
  const log = []; const stop = new AbortController(); setTimeout(() => stop.abort(), 1500);
  try { for await (const { line } of client.machine.logs(m, { follow: true, signal: stop.signal })) log.push(line); } catch {}
  say("  its log:", log.slice(-4).join(" | "));
}
const [a, b] = [all[1], all[2]], alike = b.filter((l) => a.includes(l)).length, after = (l) => l.filter((x) => Number(x.split(" ")[0]) > from + 400).map((x) => x.split(" ")[1]);
const twice = after(b).filter((v) => after(a).includes(v)).length;
say(`copies have ${alike} lines alike; made after they were started and alike in both: ${twice}`);
process.exit(0);
