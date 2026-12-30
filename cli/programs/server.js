// Answers each request with a new value from every generator of Node's, Bun's or Deno's.
const c = require("node:crypto");
const make = {
  "crypto.randomBytes": () => c.randomBytes(16).toString("hex"),
  "crypto.randomUUID": () => c.randomUUID(),
  "crypto.randomInt": () => c.randomInt(2 ** 47),
  "crypto.getRandomValues": () => Buffer.from(crypto.getRandomValues(new Uint8Array(16))).toString("hex"),
  "EC private key": () => c.generateKeyPairSync("ec", { namedCurve: "P-256" }).privateKey.export({ format: "jwk" }).d,
  "Math.random": () => Math.random(),
};
const all = () => Object.fromEntries(Object.entries(make).map(([name, one]) => [name, one()]));
require("node:http").createServer((_, answer) => answer.end(JSON.stringify(all()))).listen(8080);
