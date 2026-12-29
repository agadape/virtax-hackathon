// Takes values from every generator of Bun's, in the first thread and in two workers,
// and rests in between. With KEYS the first makes RSA keys too, in a thread of Bun's
// own. Each line is a generator, a value and the tick it was made in: see app.js.
const source = `
const c = require("node:crypto"), fs = require("node:fs");
const ticks = fs.openSync("/tmp/ticks", "a"), hex = (b) => Buffer.from(b).toString("hex");
const make = {
  randomUUID: () => c.randomUUID(),
  randomUUIDv7: () => Bun.randomUUIDv7("hex"),
  randomInt: () => c.randomInt(2 ** 47) + "-" + c.randomInt(2 ** 47),
  getRandomValues: () => hex(crypto.getRandomValues(new Uint8Array(16))),
  randomBytes: () => hex(c.randomBytes(16)),
  manyBytes: () => hex(c.randomBytes(1000)),
  ecKey: () => c.generateKeyPairSync("ec", { namedCurve: "P-256" }).privateKey.export({ format: "jwk" }).d,
  "Math.random": () => Math.random() + "-" + Math.random(),
};
const run = (name) => {
  let tick = 0;
  const data = Buffer.from(Array.from({ length: 4096 }, (_, i) => i % 256)), sum = c.createHash("sha256").update(data).digest("hex");
  const turn = async () => {
    const now = tick++;
    fs.writeSync(ticks, name + ".begins " + Date.now() + " " + now + "\\n");
    const lines = Object.entries(make).map(([kind, one]) => name + "." + kind + " " + one() + " " + now);
    const key = await crypto.subtle.generateKey({ name: "AES-GCM", length: 256 }, true, ["encrypt"]);
    lines.push(name + ".aesKey " + hex(await crypto.subtle.exportKey("raw", key)) + " " + now);
    const box = c.createCipheriv("aes-256-gcm", data.subarray(0, 32), data.subarray(0, 12));
    const open = c.createDecipheriv("aes-256-gcm", data.subarray(0, 32), data.subarray(0, 12));
    const back = open.update(Buffer.concat([box.update(data), box.final()]));
    lines.push(name + ".data " + (c.createHash("sha256").update(back).digest("hex") === sum ? "whole" : "broken") + " " + now);
    fs.writeSync(ticks, lines.join("\\n") + "\\n");
    setTimeout(turn, 4 + (now * 7) % 9);
  };
  turn();
};
`;
const worker = (name) => new Worker(URL.createObjectURL(new Blob([`${source}\nrun("${name}");`])));
new Function("require", `${source}\nrun("main");`)(require);
if (!process.env.ALONE) [worker("worker1"), worker("worker2")];
if (process.env.KEYS) {
  const c = require("node:crypto"), fs = require("node:fs"), ticks = fs.openSync("/tmp/ticks", "a");
  const make = (n) => {
    fs.writeSync(ticks, `keys.begins ${Date.now()} ${n}\n`);
    c.generateKeyPair("rsa", { modulusLength: 2048 }, (_, key) => {
      fs.writeSync(ticks, `keys.rsaKey ${Buffer.from(key.export({ format: "jwk" }).n, "base64url").toString("hex")} ${n}\n`);
      setTimeout(make, 100, n + 1);
    });
  };
  make(0);
}
