// Makes RSA keys, one after another. A copy that is made in the middle of one has
// the first half of it in common with others, and two RSA keys with one of their
// two primes in common give both away. With SYNC it makes them where JavaScript
// runs, and else in another thread, which takes a moment to begin and to answer.
const c = require("crypto"), fs = require("fs");
const ticks = fs.openSync("/tmp/ticks", "a"), write = (line) => fs.writeSync(ticks, `main.${line}\n`);
const size = { modulusLength: 2048 };
const make = (n) => {
  const done = (_, publicKey) => {
    write(`made - ${n}`);
    const der = publicKey.export({ format: "der", type: "pkcs1" }); // nine bytes, then the modulus
    write(`rsaKey ${der.subarray(9, 265).toString("hex")} ${n}`);
    setTimeout(make, 100, n + 1);
  };
  write(`begins - ${n}`);
  if (process.env.SYNC) done(null, c.generateKeyPairSync("rsa", size).publicKey);
  else c.generateKeyPair("rsa", size, done);
};
make(0);
