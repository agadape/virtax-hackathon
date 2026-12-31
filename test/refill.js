// Keeps bytes ready as undici does, which says that none is used and only then takes
// new ones. That takes a moment here, so that the agent often comes in between.
const c = require("node:crypto"), fs = require("node:fs");
const generateMask = (() => {
  const BUFFER_SIZE = 8 * 1024;
  let buffer = null, bufIdx = BUFFER_SIZE;
  const fill = (into) => { for (const end = performance.now() + 5; performance.now() < end; ); c.randomFillSync(into, 0, BUFFER_SIZE); };
  return () => {
    if (bufIdx === BUFFER_SIZE) {
      bufIdx = 0;
      fill((buffer ??= Buffer.allocUnsafeSlow(BUFFER_SIZE)));
    }
    return [buffer[bufIdx++], buffer[bufIdx++], buffer[bufIdx++], buffer[bufIdx++]];
  };
})();
let tick = 0;
setInterval(() => {
  const now = tick++;
  fs.appendFileSync("/tmp/ticks", `main.begins ${Date.now()} ${now}\n`);
  fs.appendFileSync("/tmp/ticks", `main.masks ${Array.from({ length: 4 }, generateMask).join("-")} ${now}\n`);
}, 10);
