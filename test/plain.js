// Uses Math.random and never loads the crypto module.
const fs = require("fs");
let tick = 0;
setInterval(() => {
  fs.appendFileSync("/tmp/ticks", `main.begins - ${tick}\n`);
  fs.appendFileSync("/tmp/ticks", `main.Math.random ${Math.random()} ${tick++}\n`);
}, 20);
