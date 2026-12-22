// What the host asks of the agent inside a machine.
const SERVICE = "forkaudit";

async function ask(client, machine, method) {
  const answer = await client.machine.service(machine, SERVICE).unary(`forkaudit.Guard/${method}`, new Uint8Array());
  return JSON.parse(Buffer.from(answer).toString());
}

export const report = (client, machine) => ask(client, machine, "Report");
export const release = (client, machine) => ask(client, machine, "Release");

/**
 * Captures a machine and lets it go on once the snapshot is whole: virtax says
 * nothing sooner, and a program let go before it would be copied while running.
 */
export async function capture(client, machine, options = {}, whileHeld = async () => {}) {
  const began = performance.now();
  let point;
  try {
    point = await client.machine.capture(machine, options, { wait: true });
    await whileHeld();
  } finally {
    var after = await release(client, machine);
  }
  return { point, heldMs: Math.round(performance.now() - began), source: after };
}

export async function fork(client, point, options = {}) {
  return client.machine.create({ ...options, from: await client.image.point(point) }, { wait: true });
}
