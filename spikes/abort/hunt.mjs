// Copies a machine again and again, and asks each copy whether its program lives.
import { readFileSync } from "node:fs";
import { connect } from "virtax";
import { capture, fork, report, start } from "../../cli/guard.js";

const [image, guarded, minutes] = process.argv.slice(2);
const client = await connect(), network = await client.network.get(process.env.NET);
const devices = () => [client.machine.device.net({ name: "eth0", network })];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const say = (...a) => console.log("RESULT", `[${image} ${guarded}]`, ...a);
const run = async (m, command) => Buffer.from((await client.machine.exec(m, ["sh", "-c", command])).output).toString();
const away = async (m) => { await client.machine.stop(m, { force: true, wait: true }).catch(() => {}); await client.machine.remove(m, { disks: "boot" }).catch(() => {}); };
const command = ["sh", "-c", `ulimit -c unlimited; node -e "$SRC" 2>/tmp/errors; echo "ended with $?" >>/tmp/errors; sleep 9999`];
const SRC = readFileSync(new URL("../../test/app.js", import.meta.url), "utf8");

let source, forks = 0, deaths = 0, captures = 0, sources = 0;
const give = Date.now() + Number(minutes) * 60_000;
while (Date.now() < give && deaths < 12) {
  try {
    if (!source) {
      source = await start(client, { name: `source ${++sources}`, from: await client.image.oci(image), command, env: { SRC }, devices: devices(), services: guarded === "agent" ? [{ service: "forkaudit", config: {} }] : [] });
      await sleep(7000);
    }
    const point = guarded === "agent" ? (await capture(client, source)).point : await client.machine.capture(source, {}, { wait: true });
    captures++;
    const copies = await Promise.all(Array.from({ length: 6 }, (_, i) => fork(client, point, { name: `copy ${captures}.${i}`, devices: devices() })));
    forks += copies.length;
    await sleep(1500);
    for (const [i, m] of [source, ...copies].entries()) {
      const errors = await run(m, "cat /tmp/errors; dmesg | grep -iE 'killed process|segfault|general protection|trap ' | tail -5");
      if (!errors) continue;
      deaths++;
      const state = i && guarded === "agent" ? JSON.stringify(await report(client, m)) : "";
      say(`${i ? "a copy" : "the source"} of capture ${captures} died: ${errors.trim()}`, state, (await run(m, "ls -la /core* /tmp 2>/dev/null | head; tail -3 /tmp/ticks")).replaceAll("\n", " | "));
    }
    const sick = await run(source, "cat /tmp/errors");
    await Promise.all(copies.map(away));
    await client.point.remove(point).catch(() => {});
    if (sick || captures % 25 === 0) { await away(source); source = null; }
  } catch (error) {
    say("PROBLEM", error.code ?? "", String(error.message ?? error).slice(0, 300));
    if (source) await away(source);
    source = null;
  }
  if (captures % 20 === 0) say(`so far ${captures} captures, ${forks} copies, ${deaths} dead`);
}
say(`TOTAL ${captures} captures, ${forks} copies, ${deaths} dead`);
process.exit(0);
