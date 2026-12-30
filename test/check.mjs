// The checker itself, on real machines: what it must find in each image, with
// the agent and without it. Runs it as people do.
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import { table } from "../cli/table.js";

const node = { copied: ["crypto.randomBytes", "crypto.randomUUID", "crypto.randomInt", "crypto.getRandomValues", "EC private key", "Math.random"] };
const python = { copied: ["ssl.RAND_bytes", "random.random", "random.Random()"], own: ["secrets.token_hex", "uuid.uuid4"] };
const rust = { ask: "cat /tmp/values", copied: ["rand 0.7", "rand 0.8", "StdRng 0.7", "StdRng 0.8", "first of StdRng 0.7", "first of StdRng 0.8"], state: "protected" };
const newer = { copied: [...rust.copied, "rand 0.9", "rand 0.10", "StdRng 0.9", "StdRng 0.10", "first of StdRng 0.9", "first of StdRng 0.10", "ChaCha20Rng", "ChaCha8Rng"], own: ["uuid v4", "uuid v7", "aws-lc-rs", "ring"] };
const forPlay = ["Math.random", "new Random()", "ThreadLocalRandom", "SplittableRandom"];
const cases = [
  ...["node:20-alpine", "node:22-alpine", "node:24-alpine", "node:26-alpine", "node:26-slim"].map((image) => ({ image, ...node, state: "protected" })),
  ...["python:3.12-slim", "python:3.14-alpine"].map((image) => ({ image, ...python, state: "protected" })),
  { image: "golang:1.25-alpine", copied: ["math/rand.New()"], own: ["crypto/rand", "EC private key"], state: "protected" },
  ...["ruby:3.4-alpine", "ruby:4.0-slim"].map((image) => ({ image, copied: ["rand", "Random.new"], own: ["SecureRandom.hex", "SecureRandom.uuid"], state: "protected" })),
  { image: "php:8.4-cli", copied: ["mt_rand", "Mt19937", "lcg_value"], own: ["random_bytes", "Randomizer"], state: "protected" },
  { image: "oven/bun:1.5.0-alpine", copied: ["Math.random", "crypto.randomUUID", "crypto.randomInt"], state: "partial", left: ["Math.random"] },
  { image: "oven/bun:1.4.5-alpine", copied: ["Math.random"], state: "refused" },
  { image: `${process.env.IP}:5000/libraries:1`, ask: `node -e 'fetch("http://127.0.0.1:8080").then(async (a) => console.log(await a.text()))'`,
    copied: ["nanoid 3", "nanoid 5", "nanoid 6", "uuid 8 v4", "uuid 11 v4", "uuid 11 v7", "uuid 14 v7", "uid", "socket.io session"], state: "protected" },
  // What the agent cannot repair wholly is started anew in each copy.
  { part: "restart", image: "denoland/deno:latest", given: ["--restart"], copied: node.copied, state: "ended" },
  { part: "restart", image: "mongo:8", given: ["--restart"], copied: ["session"], state: "ended" },
  { part: "restart", image: `${process.env.IP}:5000/dotnet-10.0-alpine:1`, ask: "cat /tmp/values", given: ["--restart"], copied: ["RandomNumberGenerator", "new Random()"], state: "ended" },
  // On Intel BoringSSL mixes in what the processor gives, so that only Math.random is copied there.
  ...["160", "143"].map((version) => ({ image: `${process.env.IP}:5000/chromium-${version}:1`, copied: ["page.Math.random", "worker.Math.random"], state: "partial",
    ask: `node -e 'fetch("http://127.0.0.1:8080").then(async (a) => console.log(JSON.stringify(Object.fromEntries((await a.text()).split("\\n").filter((l) => l && !l.includes(".data ")).map((l) => l.split(" "))))))'` })),
  ...["debian", "alpine"].flatMap((on) => [
    { image: `${process.env.IP}:5000/random-${on}:1`, ask: "cat /tmp/values", copied: ["after random", "after rand", "after lrand48"], state: "protected" },
    { image: `${process.env.IP}:5000/random-${on}:1`, ask: "cat /tmp/values", command: "exec twister", copied: ["after twister"], state: "protected" },
  ]),
  ...["alpine", "debian"].flatMap((on) => [
    { image: `${process.env.IP}:5000/rust-${on}:1`, ...rust, ...newer },
    { image: `${process.env.IP}:5000/rust-${on}:1`, ...rust, ...newer, command: "exec rust-play", copied: [...newer.copied, "fastrand", "SmallRng"], state: "partial", left: ["fastrand", "SmallRng"] },
  ]),
  { image: `${process.env.IP}:5000/rust-old:1`, ...rust },
  ...["8-jre", "11-jre", "17-jre-alpine", "21-jre", "25-jre-alpine"].map((java) => ({ image: `${process.env.IP}:5000/java-${java}:1`, ask: "cat /tmp/values", copied: ["SHA1PRNG", "first of SHA1PRNG", ...(java === "8-jre" ? [] : ["DRBG"]), ...forPlay], own: ["SecureRandom", "UUID.randomUUID", "EC private key"], state: "protected" })),
  ...["8.0", "10.0-alpine"].map((net) => ({ image: `${process.env.IP}:5000/dotnet-${net}:1`, ask: "cat /tmp/values", copied: ["RandomNumberGenerator", "EC private key", "new Random()", "Random.Shared"], own: ["Guid.NewGuid"], state: "partial", left: ["new Random()", "Random.Shared"] })),
  // Not told what to ask, only what must come of it.
  { part: "ports", image: "redis:8-alpine", given: ["--ports"], copied: ["6379 redis new password"], state: "protected" },
  { part: "ports", image: "mysql:8.4", given: ["--ports"], copied: ["3306 mysql login salt"], state: "protected" },
  { part: "ports", image: "gitea/gitea:latest", given: ["--ports", "--env", "GITEA__security__INSTALL_LOCK=true"], copied: ["3000 http nonce"], own: ["22 ssh key exchange cookie"], state: "partial" },
  { part: "ports", image: "nextcloud:latest", copied: [], own: ["80 http nonce", "80 http cookie oc_sessionPassphrase"], state: "partial" },
  { part: "ports", image: "traefik:latest", given: ["--command", "exec traefik --entrypoints.web.address=:443 --entrypoints.web.http.tls=true"], copied: [], own: ["443 tls random", "443 tls public key"], state: "partial" },
];

const cli = fileURLToPath(new URL("../cli/forkaudit.js", import.meta.url));
const run = (...given) => new Promise((done) => {
  const child = spawn(process.execPath, [cli, "check", "--json", "--keep", "answers.jsonl", ...given], { stdio: ["ignore", "pipe", "inherit"] });
  let said = "";
  child.stdout.on("data", (some) => (said += some));
  child.on("close", (code) => done({ code, said }));
});

const only = process.argv[2]?.split(",").filter(Boolean) ?? [];
let failed = 0;
for (const { image, ask, command, given = [], copied, own = [], state, left = [] } of cases.filter((c) => !only.length || only.some((o) => (c.part ? c.part === o : c.image.includes(o))))) {
  const began = Date.now(), { code, said } = await run(image, ...(ask ? ["--ask", ask] : []), ...(command ? ["--command", command] : []), ...given);
  const problems = [], must = (fine, what) => fine || problems.push(what);
  try {
    const found = JSON.parse(said), { alone, guarded } = found;
    console.log(`RESULT\n${table(found).map((line) => `RESULT ${line}`).join("\n")}\nRESULT JSON ${said.trim()}`);
    for (const name of copied) must(alone.values[name]?.verdict === "copied", `${name} is not found to be copied without the agent`);
    for (const name of own) must(alone.values[name]?.verdict === "own", `${name} is not found to be its own without the agent`);
    must(guarded?.state === state, `the agent says ${guarded?.state}, not ${state}`);
    for (const [name, { verdict }] of Object.entries(guarded?.values ?? {})) must(left.includes(name) ? verdict === "copied" : verdict === "own", `${name} is ${verdict} with the agent`);
    must(code === (state === "refused" || left.length ? 1 : 0), `it ended with ${code}`);
  } catch (error) { problems.push(said ? `${error}` : "it said nothing"); }
  console.log(`RESULT [${image}] ${problems.length ? `FAIL ${problems.join("; ")}` : "PASS"} in ${Math.round((Date.now() - began) / 1000)} s`);
  failed += problems.length > 0;
}
process.exit(failed ? 1 : 0);
