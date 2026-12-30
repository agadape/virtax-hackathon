// Asks the agent what it finds in programs that many people run, as their makers
// publish them. Each runs in a machine for a while, is captured, and a copy of it tells.
// usage: node test/survey.mjs <file for the answers> [image]...   without images, all
import { appendFileSync } from "node:fs";
import { GiB, connect } from "virtax";
import { SERVICE, fork, report, start, within } from "../cli/guard.js";

const chrome = "--headless=new --no-sandbox --disable-gpu --disable-dev-shm-usage --remote-debugging-port=9222 https://example.com";
const page = (at) => `curl -s http://127.0.0.1${at} >/dev/null || wget -qO- http://127.0.0.1${at} >/dev/null`;
// What a program needs to run by itself, or, if its image is a language, something to do.
export const images = {
  "quay.io/keycloak/keycloak:latest": { command: "exec /opt/keycloak/bin/kc.sh start-dev" },
  "elasticsearch:8.19.0": { env: { "discovery.type": "single-node", ES_JAVA_OPTS: "-Xms512m -Xmx512m", "xpack.security.enabled": "false" } },
  "opensearchproject/opensearch:2": { env: { "discovery.type": "single-node", OPENSEARCH_JAVA_OPTS: "-Xms512m -Xmx512m", DISABLE_SECURITY_PLUGIN: "true", DISABLE_INSTALL_DEMO_CONFIG: "true" } },
  "jenkins/jenkins:lts": { env: { JAVA_OPTS: "-Djenkins.install.runSetupWizard=false" } },
  "apache/kafka:latest": {},
  "cassandra:5": { env: { MAX_HEAP_SIZE: "512M", HEAP_NEWSIZE: "128M", CASSANDRA_BROADCAST_RPC_ADDRESS: "127.0.0.1", CASSANDRA_BROADCAST_ADDRESS: "127.0.0.1", CASSANDRA_LISTEN_ADDRESS: "127.0.0.1" } },
  "neo4j:5": { env: { NEO4J_AUTH: "none" } },
  "metabase/metabase:latest": {},
  "wordpress:latest": { ask: page("/") },
  "nextcloud:latest": { ask: page("/") },
  "httpd:latest": {},
  "openresty/openresty:alpine": { command: "mkdir -p /var/run/openresty; exec /usr/local/openresty/bin/openresty -g 'daemon off;'", ask: page("/") },
  "n8nio/n8n:latest": {},
  "ghost:latest": { env: { NODE_ENV: "development", database__client: "sqlite3", database__connection__filename: "/var/lib/ghost/content/data/x.db", database__useNullAsDefault: "true" } },
  "codercom/code-server:latest": { ask: page(":8080/") },
  "traefik:latest": {},
  "hashicorp/vault:latest": { command: "exec vault server -dev", env: { SKIP_SETCAP: "1" } },
  "hashicorp/consul:latest": { command: "exec consul agent -dev" },
  "adguard/adguardhome:latest": {},
  "prom/prometheus:latest": {},
  "registry:3": {},
  "nats:latest": {},
  "cockroachdb/cockroach:latest": { command: "exec /cockroach/cockroach start-single-node --insecure --store=type=mem,size=700MiB" },
  "ollama/ollama:latest": {},
  "influxdb:2": {},
  "clickhouse/clickhouse-server:latest": {},
  "vaultwarden/server:latest": { env: { I_REALLY_WANT_VOLATILE_STORAGE: "true" } },
  "qdrant/qdrant:latest": {},
  "getmeili/meilisearch:latest": {},
  "memcached:alpine": {},
  "eclipse-mosquitto:2": {},
  "searxng/searxng:latest": {},
  "homeassistant/home-assistant:stable": {},
  "ghcr.io/livebook-dev/livebook:latest": {},
  "chromedp/headless-shell:latest": { command: `exec /headless-shell/headless-shell ${chrome}` },
  "zenika/alpine-chrome:latest": { command: `exec chromium-browser ${chrome}` },
  "mcr.microsoft.com/dotnet/samples:aspnetapp": { ask: page(":8080/") },
  "denoland/deno:latest": { command: "exec deno eval 'setInterval(() => Deno.writeTextFileSync(\"/tmp/x\", crypto.randomUUID() + Math.random()), 50)'" },
  "elixir:1.19-alpine": { command: "exec elixir -e 'Stream.repeatedly(fn -> File.write!(\"/tmp/x\", :crypto.strong_rand_bytes(8)); Process.sleep(50) end) |> Stream.run()'" },
  "perl:5": { command: "exec perl -e 'srand; while (1) { open(F, \">/tmp/x\"); print F rand(); close F; select(undef,undef,undef,0.05) }'" },
  "julia:1": { command: "exec julia -e 'while true; write(\"/tmp/x\", string(rand())); sleep(0.05); end'" },
  "r-base:latest": { command: "exec Rscript -e 'while (TRUE) { cat(runif(1), file=\"/tmp/x\"); Sys.sleep(0.05) }'" },
};

async function survey(client, image) {
  const { command, env = {}, ask } = images[image] ?? {}, made = [], said = [];
  let point;
  try {
    const from = await within(500, "to make its disk", client.image.oci(image));
    const machine = await within(120, "to start", start(client, { name: "one", from, env, services: [{ service: SERVICE, config: {} }], cpus: 2, memory: GiB(3), ...(command ? { command: ["sh", "-c", command] } : {}) }));
    made.push(machine);
    (async () => { for await (const { line } of client.machine.logs(machine, { follow: true })) if (said.push(line) > 8) said.shift(); })().catch(() => {});
    await new Promise((done) => setTimeout(done, 75_000));
    if (ask) await client.machine.exec(machine, ["sh", "-c", ask], { timeout: 30 }).catch(() => {});
    const now = await client.machine.get(machine);
    if (now.phase !== "running") return { state: "ended by itself", now, said };
    point = await within(120, "to capture", client.machine.capture(machine, {}, { wait: true }));
    made.push(await within(120, "to copy", fork(client, point, { name: "copy" })));
    await new Promise((done) => setTimeout(done, 1500));
    return await within(60, "to tell", report(client, made[1]));
  } catch (error) {
    return { state: "no answer", said: [error.message.slice(0, 600), ...said] };
  } finally {
    const drop = (promise) => within(60, "to remove it", promise).catch(() => {});
    for (const m of made.reverse()) { await drop(client.machine.stop(m, { force: true, wait: true })); await drop(client.machine.remove(m, { disks: "boot" })); }
    if (point) await drop(client.point.remove(point));
  }
}

const [file, ...only] = process.argv.slice(2), client = await connect();
let failed = false;
for (const image of only.length ? only : Object.keys(images)) {
  const answer = JSON.stringify({ image, ...(await survey(client, image)) });
  appendFileSync(file, `${answer}\n`);
  console.log(`SURVEY ${answer}`);
  failed ||= /not what was found|could not/.test(JSON.parse(answer).refusals ?? ""); // a repair must not fail in any of them
}
process.exit(failed ? 1 : 0);
