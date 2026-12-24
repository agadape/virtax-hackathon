// Starts processes and workers all the time. Each uses the generators once and
// ends, so that a snapshot finds some being born, loading Node's crypto module or
// ending. What each makes after the snapshot must be its own in every copy.
const brief = `const fs = require("fs"), me = process.env.ME ?? "worker" + require("worker_threads").workerData;
  const write = (...line) => fs.appendFileSync("/tmp/ticks", me + "." + line.join(" ") + "\\n");
  write("begins", Date.now(), 0);
  write("Math.random", Math.random(), 0);
  const c = require("crypto");
  write("begins", Date.now(), 1);
  write("randomUUID", c.randomUUID(), 1);
  write("randomInt", c.randomInt(2 ** 47), 1);
  write("randomBytes", c.randomBytes(8).toString("hex"), 1);`;
const { Worker } = require("worker_threads"), { spawn } = require("child_process");
const start = {
  child: (n) => spawn(process.execPath, ["-e", brief], { env: { ...process.env, ME: `child${n}` }, stdio: "inherit" }),
  worker: (n) => new Worker(brief, { eval: true, workerData: n }),
};
for (const what of ["child", "child", "worker", "worker"]) {
  const again = () => start[what](start.n++).on("exit", again);
  start.n ??= 0;
  again();
}
