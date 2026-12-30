// Takes values from Deno's generators again and again: see app.js. The agent does not
// know them, so that a copy runs only if the program is started anew in it.
const ticks = Deno.openSync("/tmp/ticks", { append: true, create: true }), text = new TextEncoder();
const write = (line) => { for (let b = text.encode(line + "\n"); b.length;) b = b.subarray(ticks.writeSync(b)); };
const hex = (b) => Array.from(b, (n) => n.toString(16).padStart(2, "0")).join("");
let tick = 0;
setInterval(() => {
  const now = tick++;
  write(`main.begins ${Date.now()} ${now}`);
  write(`main.randomUUID ${crypto.randomUUID()} ${now}`);
  write(`main.getRandomValues ${hex(crypto.getRandomValues(new Uint8Array(16)))} ${now}`);
  write(`main.Math.random ${Math.random()}-${Math.random()} ${now}`);
}, 10);
