// Threads that never wait and do nothing but use one generator each, so that a
// stop comes in the middle of something almost every time.
const c = require("crypto"), fs = require("fs"), { Worker, isMainThread, workerData } = require("worker_threads");
const use = { randomBytes: () => c.randomBytes(16).toString("hex"), randomInt: () => c.randomInt(2 ** 47), randomUUID: () => c.randomUUID(), "Math.random": () => Math.random() };
if (isMainThread) for (const kind in use) new Worker(process.env.SRC, { eval: true, workerData: kind });
else for (let n = 0, one = use[workerData]; ; n++) {
  const value = one();
  if (n % 100000 === 0) fs.appendFileSync("/tmp/ticks", `hot.${workerData} ${value} ${n}\n`);
}
