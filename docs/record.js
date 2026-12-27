// Records what the page beside this shows: a machine of each program is copied into
// two, and each copy is asked for values, with virtax alone and with forkaudit.
// usage: node docs/record.js >docs/values.json   on a cluster with the agent, with
//        cli/node_modules as docs/node_modules
import { GiB, connect } from "virtax";
import { fork, report, start } from "../cli/guard.js";
import { subject } from "../cli/programs.js";

const programs = [
  { image: "redis:8-alpine", name: "Redis", value: "new password" },
  { image: "directus/directus:11", name: "Directus", value: "refresh token" },
  { image: "tomcat:11-jre21-temurin", name: "Tomcat", value: "session" },
];
const client = await connect(), sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const recorded = { run: process.env.GITHUB_RUN_ID ?? null, on: new Date().toISOString(), programs: [] };

for (const { image, name, value } of programs) {
  const { ask, ...how } = subject(image), one = { image, name, value };
  const answer = async (machine) => {
    const { code, output } = await client.machine.exec(machine, ["sh", "-c", ask], { timeout: 40 });
    const said = code === 0 && JSON.parse(Buffer.from(output).toString())[value];
    if (!said) throw new Error(`${image} gave no ${value}`);
    return said;
  };
  const until = async (machine) => { for (let i = 0; ; i++) try { return await answer(machine); } catch (error) { if (i > 90) throw error; await sleep(1000); } };
  for (const guarded of [false, true]) {
    const services = guarded ? [{ service: "forkaudit", config: {} }] : [], made = [];
    const from = await client.image.oci(how.image);
    const source = await start(client, { name: "source", from, services, cpus: 2, memory: GiB(2), ...(how.env ? { env: how.env } : {}), ...(how.command ? { command: how.command } : {}) });
    made.push(source);
    await until(source);
    await sleep(3000);
    const point = await client.machine.capture(source, {}, { wait: true });
    const copies = [];
    for (const who of ["Alice", "Bob"]) { const copy = await fork(client, point, { name: who }); made.push(copy); copies.push(copy); }
    const values = [];
    for (const copy of copies) { const all = []; while (all.length < 12) all.push(await until(copy)); values.push(all); }
    const agent = guarded ? await report(client, copies[1]) : undefined;
    one[guarded ? "guarded" : "alone"] = { alice: values[0], bob: values[1], ...(agent ? { agent } : {}) };
    for (const m of made) await client.machine.stop(m, { force: true, wait: true });
    const alike = values[0].filter((v, i) => v === values[1][i]).length;
    console.error(`${image} ${guarded ? "with forkaudit" : "virtax alone"}: ${alike} of 12 the same${agent ? `, ${agent.state}` : ""}`);
  }
  recorded.programs.push(one);
}
console.log(JSON.stringify(recorded, null, 1));
process.exit();
