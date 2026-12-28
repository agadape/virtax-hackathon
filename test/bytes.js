// Threads that do nothing but take random bytes from OpenSSL, four of them each for
// itself and one through Node's own threads, so that a snapshot comes in the middle of
// that almost every time. No file could take all that they make. Each writes down what
// it made right after it had stood still, which it does for a snapshot, and for no other
// reason that long: these are the first values of every copy.
const c = require("crypto"), fs = require("fs"), { Worker, isMainThread, workerData: me } = require("worker_threads");
const STILL = 20, KEEPS = 50; // ms, values
if (isMainThread) for (const name of ["one", "two", "three", "four", "async"]) new Worker(process.env.SRC, { eval: true, workerData: name });
else {
  let n = 0, last = performance.now(), left = KEEPS, out = "";
  const took = (begins, bytes) => { // begins is when this value was asked for
    const now = performance.now();
    if (left > 0) {
      out += `${me}.begins ${begins} ${n}\n${me}.randomBytes ${bytes.toString("hex")} ${n}\n`;
      if (!--left) { fs.appendFileSync("/tmp/ticks", out); out = ""; }
    } else if (now - last > STILL) left = KEEPS;
    last = now;
    n++;
  };
  if (me === "async") {
    const next = () => { const begins = Date.now(); c.randomBytes(16, (_, bytes) => { took(begins, bytes); next(); }); };
    next();
  } else for (;;) took(Date.now(), c.randomBytes(16));
}
