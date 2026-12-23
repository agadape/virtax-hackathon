// Makes RSA keys, one after another. A copy that is made in the middle of one has
// the first half of it in common with others, and two RSA keys with one of their
// two primes in common give both away.
const c = require("crypto"), fs = require("fs");
const write = (line) => fs.appendFileSync("/tmp/ticks", `main.${line}\n`);
const make = (n) => {
  write(`begins - ${n}`);
  c.generateKeyPair("rsa", { modulusLength: 2048 }, (_, publicKey) => {
    const der = publicKey.export({ format: "der", type: "pkcs1" }); // nine bytes, then the modulus
    write(`rsaKey ${der.subarray(9, 265).toString("hex")} ${n}`);
    setTimeout(make, 100, n + 1);
  });
};
make(0);
