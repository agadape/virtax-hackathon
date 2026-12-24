// Uses libraries that keep random bytes ready, in the main thread and in a
// thread for each that rarely waits, next to data that looks like theirs. While
// a thread is in nanoid 6 there is nothing to write, so that has one only if HOT.
const c = require("crypto"), fs = require("fs"), { Worker, isMainThread, workerData } = require("worker_threads");
const at = "/app/node_modules/", hash = (b) => c.createHash("sha256").update(b).digest("hex");
const four = (make) => Array.from({ length: 4 }, make).join("");
// Each gives only what comes from the library's own bytes, not what it counts.
const libraries = {
  nanoid3: () => require("nanoid3").nanoid,
  nanoid3Long: () => require("nanoid3").customAlphabet("0123456789abcdef", 40),
  nanoid5: async () => (await import("nanoid5")).nanoid,
  nanoid6: async () => (await import("nanoid")).nanoid,
  uuid8: () => require("uuid8").v4,
  uuid11: () => { const { v7 } = require("uuid11"); return () => v7().slice(14); },
  uid: () => { const { uid } = require("uid/secure"); return () => uid(32); },
  socketIO: () => { const { base64id } = require(at + "engine.io/build/contrib/base64id.js"); return () => base64id.generateId().slice(0, 12); },
  base64id: () => { const base64id = require("base64id"); return () => base64id.generateId().slice(0, 12); },
  ws: () => { const { Sender } = require("ws"); return () => four(() => Sender.frame(Buffer.alloc(9), { fin: true, opcode: 2, mask: true, readOnly: true, rsv1: false })[0].subarray(2, 6).toString("hex")); },
  undici: () => { const { WebsocketFrameSend } = require("undici/lib/web/websocket/frame.js"); return () => four(() => new WebsocketFrameSend(Buffer.alloc(9)).createFrame(2).subarray(2, 6).toString("hex")); },
  bundled: () => require("/app/bundled.js").nanoid,
  bundledUuid: () => require("/app/bundled.js").v4,
};
const me = isMainThread ? "main" : workerData;
const write = (tick, out) => fs.appendFileSync("/tmp/ticks", Object.entries(out).map(([k, v]) => `${me}.${k} ${v} ${tick}\n`).join(""));

// A variable and what counts next to it, as a library has them, but the bytes are the program's.
const keep = (length) => { const cipher = c.randomBytes(length); let count = 48; const was = hash(cipher); return () => hash(cipher) === was && count === 48 && ((count = 48), true); };
const alike = [256, 2688, 4096, 8192].map(keep);
const objects = [2688, 4096].map((n) => { const pool = c.randomBytes(n); return { pool, poolOffset: 64, isGeneratingBytes: false, bytesBuffer: pool, was: hash(pool) }; });
const whole = () => alike.every((same) => same()) && objects.every((o) => hash(o.pool) === o.was && o.poolOffset === 64);

(async () => {
  const all = {};
  for (const name of isMainThread ? Object.keys(libraries) : [me]) all[name] = await libraries[name]();
  if (isMainThread) {
    for (const name in all) if (!process.env.CALM && (name !== "nanoid6" || process.env.HOT)) new Worker(process.env.SRC, { eval: true, workerData: name });
    let i = 0;
    setInterval(() => {
      const tick = i++;
      write(tick, { begins: "-" });
      write(tick, { ...Object.fromEntries(Object.entries(all).map(([name, make]) => [name, make()])), ...(tick % 20 ? {} : { data: whole() ? "whole" : "BROKEN" }) });
    }, 20);
  } else {
    let n = 0;
    const turn = () => {
      write(n, { begins: "-" });
      write(n, { [me]: all[me]() });
      for (let end = Date.now() + 20; Date.now() < end; ) for (let i = 0; i < 100; i++) all[me]();
      n++;
      setImmediate(turn); // base64id takes its bytes only when it waits
    };
    turn();
  }
})();
