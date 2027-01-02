// Copy after copy of one running program, for as long as it is given. Each copy is asked at
// once, without waiting for the agent to say that it is done. Every value must be new, and
// the program must be the one that was copied: the same processes, with what they had in memory.
// With a number as the last argument, one in so many copies is itself copied from then on, so
// that the copies are children, grandchildren and so on of the first machine. After 50 generations
// it begins anew from the first: virtax keeps what each wrote as a layer of its own while machines
// beside it still run on the layers below, and a machine has 64 at most.
import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { appendFileSync, writeFileSync } from "node:fs";
import { connect } from "virtax";
import { fork, report, start, within } from "../cli/guard.js";

const [name, minutes = "3", parallel = "6", chain = "0"] = process.argv.slice(2);
const http = (ask) => `i=0; until ${ask}; do i=$((i+1)); [ $i -gt 100 ] && exit 1; sleep 0.1; done`;
const nodeApp = `const c = require("crypto"); let memory; require("http").createServer((q, a) => { if (q.url !== "/") memory = q.url.slice(1);
  let s = memory + "\\n"; for (let i = 0; i < 100; i++) s += c.randomUUID() + "\\n" + c.randomBytes(16).toString("hex") + "\\n" + Math.random() + Math.random() + "\\n"; a.end(s); }).listen(8080)`;
const pythonApp = `
import http.server, random, ssl
memory, own = [None], random.Random()
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        if self.path != "/": memory[0] = self.path[1:]
        s = "\\n".join([str(memory[0])] + ["%032x\\n%032x\\n%s" % (random.getrandbits(128), own.getrandbits(128), ssl.RAND_bytes(16).hex()) for _ in range(100)]) + "\\n"
        self.send_response(200); self.end_headers(); self.wfile.write(s.encode())
http.server.HTTPServer(("", 8080), H).serve_forever()`;
// How to run each, how to leave something in its memory, and how to ask for that and for new values.
const programs = {
  redis: { image: "redis:8-alpine", command: "exec redis-server --save '' --appendonly no", process: "redis-server",
    leave: (m) => `redis-cli set memory ${m} && redis-cli eval "for i = 1, 100000 do redis.call('set', 'k' .. i, i) end return 1" 0`,
    ask: `echo "$(redis-cli get memory) $(redis-cli dbsize) $(redis-cli info server | grep '^run_id' | tr -d '\\r')"; yes 'acl genpass' | head -200 | redis-cli` },
  node: { image: "node:26-alpine", command: 'exec node -e "$PROGRAM"', env: { PROGRAM: nodeApp }, process: "node|MainThread|node-MainThread",
    leave: (m) => http(`wget -qO- http://127.0.0.1:8080/${m}`), ask: http("wget -qO- http://127.0.0.1:8080/") },
  python: { image: "python:3.14-alpine", command: 'exec python -c "$PROGRAM"', env: { PROGRAM: pythonApp }, process: "python",
    leave: (m) => http(`wget -qO- http://127.0.0.1:8080/${m}`), ask: http("wget -qO- http://127.0.0.1:8080/") },
  // nginx keeps nothing for its visitors, so here only the processes can tell.
  nginx: { image: "nginx:1.29-alpine", command: `echo 'server { listen 80; location / { return 200 "$request_id\\n"; } }' >/etc/nginx/conf.d/default.conf; exec nginx -g 'daemon off;'`, process: "nginx",
    leave: () => http("curl -sf http://127.0.0.1/"), ask: "echo; curl -sf 'http://127.0.0.1/[1-300]'" },
  tomcat: { image: "tomcat:11.0-jre21", process: "java",
    command: `mkdir -p $CATALINA_HOME/webapps/ROOT; echo '<% if (request.getParameter("m") != null) application.setAttribute("m", request.getParameter("m")); %><%= application.getAttribute("m") %> <%= session.getId() %>' >$CATALINA_HOME/webapps/ROOT/index.jsp; exec catalina.sh run`,
    leave: (m) => http(`curl -sf "http://127.0.0.1:8080/?m=${m}"`), ask: "curl -sf 'http://127.0.0.1:8080/?[1-100]' | awk 'NR == 1 { print $1 } { print $2 }'" },
};
// Valkey is asked as Redis is, and so are the two that came from one MySQL.
programs.valkey = { image: "valkey/valkey:9-alpine", command: programs.redis.command.replace("redis", "valkey"), process: "valkey-server",
  leave: (m) => programs.redis.leave(m).replaceAll("redis-cli", "valkey-cli"), ask: programs.redis.ask.replaceAll("redis-cli", "valkey-cli") };
// A table that is kept in memory only, and is empty in a server that was started again.
const sql = (image, env, client, extra = {}) => ({ image, env, process: `${client}d`, ...extra,
  leave: (m) => `until ${client} -h127.0.0.1 -uroot -e "create database if not exists t; create table t.m (v varchar(40)) engine=memory; insert into t.m values ('${m}')"; do sleep 1; done`,
  ask: `${client} -h127.0.0.1 -uroot -NB t -e "select v from m; with recursive n as (select 1 as i union all select i + 1 from n where i < 150) select hex(random_bytes(16)), concat('rand:', rand(), '-', rand()) from n" | tr '\\t' '\\n'` });
programs.mysql = sql("mysql:8.4", { MYSQL_ALLOW_EMPTY_PASSWORD: "1" }, "mysql", { command: "exec docker-entrypoint.sh mysqld" });
programs.mariadb = sql("mariadb:11", { MARIADB_ALLOW_EMPTY_ROOT_PASSWORD: "1" }, "mariadb", { command: "install -d -o mysql /run/mysqld; exec docker-entrypoint.sh mariadbd" }); // a machine's /run is empty
// In PostgreSQL what is asked is a connection that was open when the machine was copied, and what
// it must remember is a setting of that connection. Autovacuum would start processes of its own.
programs.postgres = { image: "postgres:18-alpine", env: { POSTGRES_HOST_AUTH_METHOD: "trust" }, process: "postgres",
  command: `(until pg_isready -q -h 127.0.0.1 -U postgres; do sleep 1; done; psql -h 127.0.0.1 -U postgres -qc 'create extension if not exists pgcrypto'; mkfifo /tmp/in; exec psql -h 127.0.0.1 -U postgres -qAt <>/tmp/in) & exec docker-entrypoint.sh postgres -c autovacuum=off`,
  leave: (m) => `until [ -p /tmp/in ]; do sleep 1; done; echo "set my.memory = '${m}';" >/tmp/in`,
  ask: String.raw`o=/tmp/$(cat /proc/sys/kernel/random/uuid); printf '%s\n' "\\o $o.part" "select current_setting('my.memory');" "select unnest(array[gen_random_uuid()::text, encode(gen_random_bytes(16), 'hex'), random()::text || random()::text]) from generate_series(1, 100);" "\\o" "\\! mv $o.part $o" >/tmp/in; until [ -s $o ]; do sleep 0.05; done; cat $o; rm $o` };
const rubyApp = `require "socket"; require "openssl"
memory, own = nil, Random.new
server = TCPServer.new("0.0.0.0", 8080)
loop { c = server.accept; path = c.gets.to_s.split[1].to_s; while (l = c.gets) && l != "\\r\\n"; end
  memory = path[1..] if path.size > 1
  s = ([memory.to_s] + Array.new(100) { ["%032x" % rand(2**128), "%032x" % own.rand(2**128), OpenSSL::Random.random_bytes(16).unpack1("H*")] }).join("\\n") + "\\n"
  c.write("HTTP/1.0 200 OK\\r\\nContent-Length: #{s.bytesize}\\r\\n\\r\\n" + s); c.close }`;
programs.ruby = { image: "ruby:4.0-alpine", command: 'exec ruby -e "$PROGRAM"', env: { PROGRAM: rubyApp }, process: "ruby", leave: programs.node.leave, ask: programs.node.ask };
const program = programs[name], client = await connect(), network = await client.network.get(process.env.NET);
const devices = () => [client.machine.device.net({ name: "eth0", network })];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function run(m, command) {
  const { code, output, errors } = await within(90, "an answer", client.machine.exec(m, ["sh", "-c", command]));
  if (code) throw new Error(`asked, it ended with ${code}: ${Buffer.from(errors)} ${Buffer.from(output).toString().slice(0, 200)}`);
  return Buffer.from(output).toString();
}
// The processes, each with the moment it began: a program that was started again has others.
const processes = `awk '$2 ~ /^[(](${program.process})[)]$/ { printf "%s/%s ", $1, $22 }' /proc/[0-9]*/stat; echo`;
async function ask(m) {
  const [same, memory, ...values] = (await run(m, `${processes}; ${program.ask}`)).split("\n");
  return { was: `${same}${memory}`, values: values.filter(Boolean) };
}
async function remove(m) {
  await client.machine.stop(m, { force: true, wait: true });
  await client.machine.remove(m, { disks: "all" });
}

async function captured(guarded) {
  const source = await start(client, { name: `${name} ${guarded ? "with" : "without"}`, from: await client.image.oci(`docker.io/${program.image.includes("/") ? "" : "library/"}${program.image}`), command: ["sh", "-c", program.command], env: program.env ?? {}, devices: devices(), services: guarded ? [{ service: "forkaudit", config: {} }] : [] });
  await sleep(10000);
  await run(source, program.leave(randomBytes(16).toString("hex")));
  const { was, values } = await ask(source); // so that each generator is in use
  if (!was.includes("/") || values.length < 100) throw new Error(`the program is not as it should be: ${was}, ${values.length} values`);
  await sleep(2000);
  const point = await client.machine.capture(source, {}, { wait: true });
  return { source, point, was };
}

const file = `values-${name}`, counts = { program: name, image: program.image, copies: 0, generations: 1, lines: 1, repaired: 0, intact: 0, failed: 0, values: 0, states: {} }, took = [], problems = [];
const keep = (to, owner, values) => appendFileSync(to, values.map((v) => `${v} ${owner}\n`).join(""));
/**
 * Counts the values that were given before. Those of MySQL's RAND() are counted apart: MySQL starts
 * it for each connection from one of 2^30 seeds (THD::THD in sql_class.cc), so among n servers that
 * have nothing in common about n^2 / 2^31 pairs give the same.
 */
function repeated(of) {
  execFileSync("sort", ["-S", "1G", "-k1,1", "-o", `${of}.sorted`, of], { env: { ...process.env, LC_ALL: "C" } });
  const program = `$1 "" == last { if (last ~ /^rand:/) weak++; else { n++; if (n < 9) print $0, "and", owner >"/dev/stderr" } } { last = $1; owner = $2 } END { print n + 0, weak + 0 }`;
  const [strong, rand] = String(execFileSync("awk", [program, `${of}.sorted`], { stdio: ["ignore", "pipe", "inherit"] })).split(" ").map(Number);
  return { repeated: strong, rand };
}

// Without the agent this must find what is copied, or it would find nothing with it either.
writeFileSync(`${file}-without`, "");
{
  const { source, point } = await captured(false);
  keep(`${file}-without`, "source", (await ask(source)).values);
  for (let i = 0; i < 3; i++) {
    const m = await fork(client, point, { name: `${name} without ${i}`, devices: devices() });
    keep(`${file}-without`, i, (await ask(m)).values);
    await remove(m);
  }
  await remove(source);
  counts.withoutAgent = { copies: 3, ...repeated(`${file}-without`) };
  console.log("RESULT without the agent", JSON.stringify(counts.withoutAgent));
}

writeFileSync(file, "");
const { source, point, was } = await captured(true), until = Date.now() + Number(minutes) * 60000;
const fromSource = async () => { const a = await ask(source); if (a.was !== was) problems.push(`the source is another: ${a.was}`); keep(file, "source", a.values); counts.values += a.values.length; };
await fromSource();
// The point that copies are made from now, and how many are being made from it.
let now = { point, copies: 0, generation: 1 }, taking = false;
async function leave(of) {
  if (--of.copies === 0 && of !== now && of.point !== point) await within(60, "an end", client.point.remove(of.point)).catch((error) => console.log(`a point is still there: ${error.message}`));
}
/** From here on copies are made from this copy, which goes on too and must not give what they give. */
async function goOnFrom(m, n) {
  const generation = now.generation + 1;
  now = { point: await within(120, "a point", client.machine.capture(m, {}, { wait: true })), copies: 0, generation };
  counts.generations = Math.max(counts.generations, generation);
  const answer = await ask(m);
  keep(file, `${n} again`, answer.values);
  counts.values += answer.values.length;
  if (answer.was !== was) problems.push(`copy ${n} is another after it was copied: ${answer.was}`);
}
async function one(n) {
  let m;
  const of = now;
  of.copies++;
  try {
    const began = Date.now();
    m = await within(90, "a start", fork(client, of.point, { name: `${name} ${n}`, devices: devices() }));
    counts.copies++;
    const answer = await ask(m);
    took.push(Date.now() - began);
    keep(file, n, answer.values);
    counts.values += answer.values.length;
    if (answer.was === was) counts.intact++; else problems.push(`copy ${n} is another: ${answer.was} and not ${was}`);
    const told = await within(30, "a report", report(client, m));
    counts.states[told.state] = (counts.states[told.state] ?? 0) + 1;
    if (["protected", "partial"].includes(told.state)) counts.repaired++; else problems.push(`copy ${n} is ${JSON.stringify(told)}`);
    if (of === now && of.generation === 50) {
      now = { point, copies: 0, generation: 1 };
      counts.lines++;
    } else if (Number(chain) && n % Number(chain) === 0 && of === now && !taking) {
      taking = true;
      await goOnFrom(m, n).finally(() => { taking = false; });
    }
  } catch (error) {
    counts.failed++;
    problems.push(`copy ${n}: ${error.code ?? ""} ${error.message}`);
  }
  if (m) await within(60, "an end", remove(m)).catch((error) => console.log(`copy ${n} is still there: ${error.message}`));
  await leave(of);
}
let next = 0, said = Date.now();
await Promise.all(Array.from({ length: Number(parallel) }, async () => {
  while (Date.now() < until && problems.length < 50) {
    const n = next++;
    await one(n);
    if (n % 100 === 99) await fromSource().catch((error) => problems.push(`the source: ${error.message}`));
    if (Date.now() - said > 300000) { said = Date.now(); console.log(new Date().toISOString(), JSON.stringify(counts), `${problems.length} problems`); }
  }
}));
Object.assign(counts, repeated(file));
const expected = counts.copies ** 2 / 2 ** 31, pairs = counts.rand / 150;
took.sort((a, b) => a - b);
counts.firstAnswerMs = { middle: took[took.length >> 1], "99 of 100": took[Math.floor(took.length * 0.99)], longest: took.at(-1) };
counts.disksLeft = (await client.disk.list()).length;
console.log("RESULT", JSON.stringify(counts));
for (const p of problems) console.log("PROBLEM", p.slice(0, 1500));
writeFileSync(`clones-${name}.json`, `${JSON.stringify(counts)}\n`);
process.exit(problems.length || counts.repeated || pairs > expected + 5 * Math.sqrt(expected) + 2 || !counts.withoutAgent.repeated || counts.copies !== counts.intact ? 1 : 0);
