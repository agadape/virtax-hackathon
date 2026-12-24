// Makes RSA keys, one after another. A copy that is made in the middle of one has
// the first half of it in common with others, and two RSA keys with one of their
// two primes in common give both away. With SYNC it makes them where JavaScript
// runs, and else in another thread, which takes a moment to begin and to answer.
// With BITS a key can take longer than a snapshot may wait, and it only ticks.
const c = require("crypto"), fs = require("fs");
const ticks = fs.openSync("/tmp/ticks", "a"), write = (line) => fs.writeSync(ticks, `main.${line}\n`);
const size = { modulusLength: Number(process.env.BITS ?? 2048) };
const make = (n) => {
  const done = (_, publicKey) => {
    write(`made - ${n}`);
    write(`rsaKey ${Buffer.from(publicKey.export({ format: "jwk" }).n, "base64url").toString("hex")} ${n}`);
    setTimeout(make, 100, n + 1);
  };
  write(`begins ${Date.now()} ${n}`);
  if (process.env.SYNC) done(null, c.generateKeyPairSync("rsa", size).publicKey);
  else c.generateKeyPair("rsa", size, done);
};
if (process.env.BITS) setInterval(() => write(`begins ${Date.now()} -\nmain.data whole -`), 200);
make(0);
