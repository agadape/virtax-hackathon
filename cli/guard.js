// What the host asks of the agent inside a machine.
export const SERVICE = "forkaudit";

async function ask(client, machine, method) {
  const answer = await client.machine.service(machine, SERVICE).unary(`/forkaudit.Guard/${method}`, new Uint8Array());
  return JSON.parse(Buffer.from(answer).toString());
}

export const report = (client, machine) => ask(client, machine, "Report");

/** Makes a machine and answers with it once it runs. */
export async function start(client, options) {
  const { arrived, calledOff, why } = await client.machine.create(options, { wait: true });
  if (!arrived) throw new Error(`the machine did not start: ${calledOff ? why : "something else was asked of it"}`);
  return arrived;
}

export const fork = async (client, point, options = {}) => start(client, { ...options, from: await client.image.point(point) });

/** Gives up what does not end: virtax waits also for what will never be. */
export function within(seconds, what, promise) {
  let timer;
  const late = new Promise((_, no) => { timer = setTimeout(() => no(new Error(`${what} took longer than ${seconds} seconds`)), seconds * 1000); });
  return Promise.race([promise, late]).finally(() => clearTimeout(timer));
}
