// Uses every generator from the main thread, two workers and a child process,
// next to data that looks like the memory the agent repairs. With LATE it uses
// none before /tmp/go is there, which is after the snapshot. With BUSY a worker
// never waits. With CHURN workers come and go, and the memory they leave is used
// for data. BIG is how many bytes of a buffer the main thread has, and HEAP how many
// MB of objects.
const c = require("crypto"), fs = require("fs"), w = require("worker_threads"), cp = require("child_process"), vm = require("vm");
const me = process.env.CHILD ? "child" : w.isMainThread ? "main" : "worker" + w.workerData;
const src = process.env.SRC, late = Boolean(process.env.LATE);
if (me === "main") {
  for (const n of [1, 2]) new w.Worker(src, { eval: true, workerData: n });
  cp.spawn(process.execPath, ["-e", src], { env: { ...process.env, CHILD: "1" }, stdio: "inherit" });
}
const oldContext = vm.createContext({});
const some = (n, make) => Array.from({ length: late ? 0 : n }, make);
const doubles = some(100, () => Array.from({ length: 64 }, Math.random));
const typed = some(100, () => Float64Array.from({ length: 64 }, Math.random));
const buffers = some(100, () => c.randomBytes(2048));
for (const n of some(20, (_, n) => n)) buffers.push(Buffer.from(c.hkdfSync("sha256", "k", "s", String(n), 2048)), new Uint8Array(c.randomBytes(6144)));
const zeros = Array.from({ length: 100 }, () => new Array(64).fill(0).concat(0.5).slice(0, 64));
const hash = (...all) => { const h = c.createHash("sha256"); for (const x of all) h.update(x); return h.digest("hex"); };
const sum = () => hash(...[...doubles, ...zeros].map((x) => Float64Array.from(x)), ...typed, ...buffers);
const was = sum(), later = []; // the last with what their hash was
const big = process.env.BIG && me === "main" ? Buffer.alloc(Number(process.env.BIG), 7) : null;
const heap = Array.from({ length: me === "main" ? Number(process.env.HEAP ?? 0) * 10000 : 0 }, (_, n) => ({ n, half: n / 2 + 0.1, name: "name" + n }));

// Each line is a generator, a value and the tick it was made in. A tick says that
// it begins: a value the snapshot caught between being made and being written is
// in every copy, and no fault of the generator's.
const write = (tick, out) => fs.appendFileSync("/tmp/ticks", Object.entries(out).map(([k, v]) => `${me}.${k} ${v} ${tick}\n`).join(""));
let i = 0, go = !late, churned = 0;
const brief = `const c = require("crypto"), me = "churn" + require("worker_threads").workerData, write = (l) => require("fs").appendFileSync("/tmp/ticks", l);
  write(me + ".begins - 0\\n");
  write(me + ".randomUUID " + c.randomUUID() + " 0\\n" + me + ".randomInt " + c.randomInt(2 ** 47) + " 0\\n" + me + ".Math.random " + Math.random() + " 0\\n");`;
const churn = () => new w.Worker(brief, { eval: true, workerData: churned++ }).on("exit", () => {
  for (const n of [2048, 6144, 6144]) { const b = c.randomBytes(n); later.push([b, hash(b)]); }
  if (later.length > 90) later.splice(0, 30);
  churn();
});
if (process.env.CHURN && me === "main") for (let n = 0; n < 3; n++) churn();
const tick = () => {
  if (!(go ||= fs.existsSync("/tmp/go"))) return;
  const now = i++;
  write(now, { begins: process.env.BIG ? Date.now() : "-" }); // the time tells a test how long the program was held
  c.randomBytes(8, (_, b) => write(now, { randomBytesAsync: b.toString("hex") }));
  const out = {
    randomBytes: c.randomBytes(8).toString("hex"), randomUUID: c.randomUUID(), randomInt: c.randomInt(2 ** 47),
    getRandomValues: Buffer.from(c.webcrypto.getRandomValues(new Uint8Array(8))).toString("hex"), "Math.random": Math.random(),
  };
  if (now % 5 === 0) {
    // Not as a JWK: there Node 20 sometimes aborts, copied or not, when a garbage collection wants the lock it holds.
    out.ecKey = hash(c.generateKeyPairSync("ec", { namedCurve: "P-256" }).privateKey.export({ format: "der", type: "pkcs8" }));
    out.oldContext = vm.runInContext("Math.random()", oldContext);
    out.newContext = vm.runInNewContext("Math.random()");
  }
  if (now % 20 === 0) out.data = sum() === was && later.every(([b, h]) => hash(b) === h) && (!big || big[now * 4096] === 7) && (!heap.length || heap[now * 99].name === "name" + now * 99) ? "whole" : "BROKEN";
  write(now, out);
};
if (process.env.BUSY && me === "worker1") {
  for (let n = 0; ; n++) { Math.random(); if (n % 8 === 0) c.randomUUID(); if (n % 400000 === 0) tick(); }
} else setInterval(tick, 20);
