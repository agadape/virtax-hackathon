// One Redis is copied into two, one for Alice and one for Bob. Each copy makes a
// password of its own with ACL GENPASS. Then Alice tries hers on Bob's Redis.
// Once with virtax alone, once with forkaudit in the machine.
// usage: node cli/demo/redis.js
import { fileURLToPath } from "node:url";
import { GiB, connect } from "virtax";
import { SERVICE, capture, fork, report, start } from "../guard.js";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
// What the owner of a new copy does first.
const setUp = (name) => `p=$(redis-cli acl genpass); redis-cli mset owner ${name} secret "${name}'s own data" >/dev/null
  redis-cli acl setuser owner on ">$p" '~*' '+@all' >/dev/null; redis-cli acl setuser default off >/dev/null; echo $p`;

async function twins(client, network, guarded) {
  const made = [];
  const devices = () => [client.machine.device.net({ name: "eth0", network })];
  const run = async (machine, command) => {
    const { output, errors } = await client.machine.exec(machine, ["sh", "-c", command], { timeout: 10 });
    return Buffer.from(output.length ? output : errors).toString().trim();
  };
  const keep = async (machine) => { made.push(await machine); return machine; };
  try {
    console.log(`\n${guarded ? "With forkaudit" : "virtax alone"}`);
    const services = guarded ? [{ service: SERVICE, config: {} }] : [];
    const source = await keep(start(client, { name: "redis", from: await client.image.oci("docker.io/library/redis:8-alpine"), devices: devices(), memory: GiB(1), services }));
    while ((await run(source, "redis-cli ping")) !== "PONG") await sleep(500);
    const point = guarded ? (await capture(client, source)).point : await client.machine.capture(source, {}, { wait: true });
    const [alice, bob] = [await keep(fork(client, point, { name: "alice", devices: devices() })), await keep(fork(client, point, { name: "bob", devices: devices() }))];
    const hers = await run(alice, setUp("Alice")), his = await run(bob, setUp("Bob"));
    console.log(`  Alice's new password  ${hers}\n  Bob's new password    ${his}`);
    const address = (await run(bob, "ip -4 -o addr show eth0")).match(/inet ([\d.]+)/)?.[1];
    const got = await run(alice, `redis-cli -h ${address} --user owner --pass ${hers} --no-auth-warning get secret`);
    console.log(`  Alice logs in to Bob's Redis at ${address} with her own password, and reads: ${got}`);
    if (guarded) console.log(`  the agent in Bob's machine: ${JSON.stringify(await report(client, bob))}`);
    return { same: hers === his, read: got.includes("Bob's own data") };
  } finally {
    for (const m of made) await client.machine.stop(m, { force: true, wait: true }).catch(() => {});
  }
}

/** Whether Alice reads what is Bob's with virtax alone, and does not with the agent. */
export async function redis(client) {
  const given = process.env.NET, network = given ? await client.network.get(given) : await client.network.create({ name: "forkaudit demo" });
  try {
    const alone = await twins(client, network, false), guarded = await twins(client, network, true);
    const fine = alone.same && alone.read && !guarded.same && !guarded.read;
    console.log(fine ? "\nThe same password in both copies without forkaudit, and one of its own in each with it." : "\nThis is not what was expected.");
    return fine;
  } finally {
    if (!given) await client.network.remove(network).catch(() => {});
  }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) process.exit((await redis(await connect())) ? 0 : 1);
