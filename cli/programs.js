// What to run in a machine, and what to ask of it.
import { readFileSync } from "node:fs";
import { popular } from "./popular.js";

const at = "http://127.0.0.1:8080", fetched = `'fetch("${at}").then(async (a) => console.log(await a.text()))'`;

/** Programs that use every generator of a runtime, for its plain image, and what in that image can ask them. */
const runtimes = [
  { image: /(^|\/)node(:|@|$)/, source: "server.js", run: 'exec node -e "$PROGRAM"', ask: `node -e ${fetched}` },
  { image: /(^|\/)bun(:|@|$)/, source: "server.js", run: 'exec bun -e "$PROGRAM"', ask: `bun -e ${fetched}` },
  { image: /(^|\/)deno(:|@|$)/, source: "server.js", run: 'exec deno eval --ext=cjs "$PROGRAM"', ask: `deno eval ${fetched}` },
  { image: /(^|\/)python(:|@|$)/, source: "server.py", run: 'exec python -c "$PROGRAM"', ask: `python -c 'import urllib.request as u; print(u.urlopen("${at}").read().decode())'` },
  { image: /(^|\/)golang(:|@|$)/, source: "server.go", run: 'cd /tmp && printf %s "$PROGRAM" > main.go && go build -o server main.go && exec ./server', ask: `wget -qO- ${at} || curl -fsS ${at}` },
  { image: /(^|\/)ruby(:|@|$)/, source: "server.rb", run: 'exec ruby -e "$PROGRAM"', ask: `ruby -rnet/http -e 'puts Net::HTTP.get(URI("${at}"))'` },
  { image: /(^|\/)php(:|@|$)/, source: "server.php", run: 'exec php -r "$PROGRAM"', ask: `php -r 'echo file_get_contents("${at}");'` },
];

/** An image as registries name it: Docker's short names are those of its Hub. */
function full(image) {
  const [first, ...rest] = image.split("/");
  return rest.length && /[.:]|^localhost$/.test(first) ? image : `docker.io/${rest.length ? "" : "library/"}${image}`;
}

/**
 * What to run and what to ask for an image: what is given, else what is known of it, else
 * a program of ours. Without `ask` in the answer there is nothing but its ports to ask.
 */
export function subject(image, given = {}) {
  const known = given.ask || given.command ? given : popular.find((p) => p.image.test(image)), runtime = runtimes.find((r) => r.image.test(image));
  if (known || given.ports || !runtime) {
    const { command, ask } = known ?? {}, env = { ...known?.env, ...given.env };
    return { image: full(image), ...(ask && !given.ports ? { ask } : {}), ...(command ? { command: ["sh", "-c", command] } : {}), ...(Object.keys(env).length ? { env } : {}) };
  }
  const PROGRAM = readFileSync(new URL(`programs/${runtime.source}`, import.meta.url), "utf8");
  return { image: full(image), command: ["sh", "-c", runtime.run], env: { PROGRAM }, ask: runtime.ask };
}
