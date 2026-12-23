// What to run in a machine, and what to ask of it.
import { readFileSync } from "node:fs";

/** Programs that use every generator of a runtime, for its plain image. */
const runtimes = [
  { image: /(^|\/)node:/, run: 'node -e "$PROGRAM"', source: "server.js" },
  { image: /(^|\/)bun:/, run: 'bun -e "$PROGRAM"', source: "server.js" },
  { image: /(^|\/)python:/, run: 'python -c "$PROGRAM"', source: "server.py" },
  { image: /(^|\/)golang:/, run: 'cd /tmp && printf %s "$PROGRAM" > main.go && exec go run main.go', source: "server.go" },
];

/** What to run and what to ask for an image: what is given, else a program of ours. */
export function subject(image, { command, ask } = {}) {
  if (ask) return { image, ask, ...(command ? { command: ["sh", "-c", command] } : {}) };
  const runtime = runtimes.find((r) => r.image.test(image));
  if (!runtime) throw new Error(`${image}: say with --ask what to ask it, such as 'wget -qO- localhost:3000/login'`);
  const PROGRAM = readFileSync(new URL(`programs/${runtime.source}`, import.meta.url), "utf8");
  return { image, command: ["sh", "-c", runtime.run], env: { PROGRAM }, ask: "wget -qO- http://127.0.0.1:8080" };
}
