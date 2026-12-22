// Uses every generator from the main thread, two workers and a child process,
// next to data that looks like the memory the agent repairs.
const c = require("crypto"), fs = require("fs"), w = require("worker_threads"), cp = require("child_process");
const me = process.env.CHILD ? "child" : w.isMainThread ? "main" : "worker" + w.workerData;
const src = process.env.SRC;
if (me === "main") {
  for (const n of [1, 2]) new w.Worker(src, { eval: true, workerData: n });
  cp.spawn(process.execPath, ["-e", src], { env: { ...process.env, CHILD: "1" }, stdio: "inherit" });
}
const doubles = Array.from({ length: 100 }, () => Array.from({ length: 64 }, Math.random));
const typed = Array.from({ length: 100 }, () => Float64Array.from({ length: 64 }, Math.random));
const buffers = Array.from({ length: 100 }, () => c.randomBytes(2048));
for (let n = 0; n < 20; n++) buffers.push(Buffer.from(c.hkdfSync("sha256", "k", "s", String(n), 2048)), new Uint8Array(c.randomBytes(6144)));
const sum = () => { const h = c.createHash("sha256"); for (const x of doubles) h.update(Float64Array.from(x)); for (const x of typed) h.update(x); for (const x of buffers) h.update(x); return h.digest("hex"); };
const was = sum();
const big = process.env.BIG && me === "main" ? Buffer.alloc(Number(process.env.BIG), 7) : null;
let i = 0;
setInterval(() => {
  const out = {
    randomBytes: c.randomBytes(8).toString("hex"), randomUUID: c.randomUUID(), randomInt: c.randomInt(2 ** 47),
    getRandomValues: Buffer.from(c.webcrypto.getRandomValues(new Uint8Array(8))).toString("hex"), "Math.random": Math.random(),
  };
  if (i % 5 === 0) out.ecKey = c.generateKeyPairSync("ec", { namedCurve: "P-256" }).privateKey.export({ format: "jwk" }).d;
  if (i++ % 20 === 0) out.data = sum() === was && (!big || big[i * 4096] === 7) ? "whole" : "BROKEN";
  fs.appendFileSync("/tmp/ticks", Object.entries(out).map(([k, v]) => `${me}.${k} ${v}\n`).join(""));
}, 20);
