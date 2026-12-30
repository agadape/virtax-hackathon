import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { randomBytes, randomUUID } from "node:crypto";
import http from "node:http";
import https from "node:https";
import net from "node:net";
import { mkdtempSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { anyPort, hello, listening, named } from "./ports.js";

/** virtax, as far as these need it: its machine is this computer, where only these servers are. */
async function machine(t, ...servers) {
  const ports = [];
  for (const server of servers) {
    await new Promise((done) => server.listen(0, "127.0.0.1", done));
    ports.push(server.address().port);
    t.after(() => { server.close(); server.closeAllConnections?.(); });
  }
  const line = (port, i) => `   ${i}: 0100007F:${(1000 + i).toString(16).toUpperCase().padStart(4, "0")} 00000000:0000 0A 00000000:00000000`;
  return {
    machine: {
      fs: { read: async (_, file) => { if (file !== "/proc/1/net/tcp") throw new Error("nothing is at this path"); return Buffer.from(ports.map(line).join("\n")); } },
      async tunnel(_, port) {
        const socket = net.connect(ports[port - 1000], "127.0.0.1");
        await new Promise((done, fail) => socket.once("connect", done).once("error", fail));
        socket.on("error", () => {});
        return { output: socket, write: (b) => new Promise((done) => socket.write(b, () => done())), end: async () => { socket.end(); }, close: async () => { socket.destroy(); } };
      },
    },
  };
}

/** Asks until all ports are known, as the check does. */
async function ask(client) {
  const of = anyPort(client, undefined, 1);
  for (let i = 0; ; i++) try { return [await of("m"), await of("m")]; } catch (error) { if (i > 2) throw error; }
}

test("the ports that something listens at", () => {
  assert.deepEqual(listening(`  sl  local_address rem_address   st
   0: 00000000:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1
   1: 0100007F:0CEA 00000000:0000 0A 00000000:00000000
   2: 0100007F:1F90 0100007F:C000 01 00000000:00000000
   0: 00000000000000000000000000000000:0050 00000000000000000000000000000000:0000 0A 00000000:00000000`), [80, 3306, 8080]);
});

test("a site is asked as a new visitor, also where it sends one to", async (t) => {
  const site = http.createServer((q, a) => {
    if (q.url === "/") return a.writeHead(302, { location: "/login", "set-cookie": "s4f9a01b2c3d.session=" + encodeURIComponent("s:" + randomUUID()) + "; Path=/" }).end();
    if (q.url.startsWith("/socket.io/")) return a.end(`0{"sid":"${randomBytes(15).toString("base64url")}","upgrades":["websocket"],"pingInterval":25000}`);
    if (q.url !== "/login") return a.writeHead(404).end(randomUUID());
    a.setHeader("x-request-id", randomUUID()); a.setHeader("x-took", "0.0123456"); a.setHeader("x-count", "req-000017");
    a.end(`<!doctype html><link href="/main-3f9a77b1c2.css"><input type="hidden" name="csrf" value="${/4f9a01b2c3d.session=/.test(q.headers.cookie) ? randomBytes(12).toString("hex") : "nobody"}">`);
  });
  const [one, two] = await ask(await machine(t, site));
  const names = ["1000 http cookie *.session", "1000 http header x-request-id", "1000 http field csrf", "1000 http socket.io after sid"];
  for (const name of names) assert.ok(one.get(name) && one.get(name) !== two.get(name), name + " " + one.get(name));
  assert.ok(!one.has("1000 http header x-took") && !one.has("1000 http header x-count"));
});

test("servers that speak first, or in their own way", async (t) => {
  const salt = Buffer.from("a1b2c3d4e5f6a7b8c9d0"), greets = (bytes) => net.createServer((s) => { s.on("error", () => {}); s.write(bytes()); });
  const mysql = () => { const b = Buffer.concat([Buffer.from([10]), Buffer.from("8.4.0\0"), Buffer.from([7, 0, 0, 0]), salt.subarray(0, 8), Buffer.alloc(19), salt.subarray(8), Buffer.from("\0caching\0")]); return Buffer.concat([Buffer.from([b.length, 0, 0, 0]), b]); };
  const ssh = () => Buffer.concat([Buffer.from("SSH-2.0-test\r\n"), Buffer.from([0, 0, 1, 0, 6, 20]), Buffer.from("0123456789abcdef"), Buffer.alloc(40)]);
  const redis = net.createServer((s) => { s.on("error", () => {}); s.on("data", (b) => s.end(b.toString().startsWith("ACL") ? `$64\r\n${"ab".repeat(32)}\r\n` : "-ERR unknown command\r\n")); });
  const [found] = await ask(await machine(t, greets(mysql), greets(ssh), greets(() => 'INFO {"nonce":"Zm9vYmFyYmF6","port":4222}\r\n'), redis));
  assert.deepEqual(Object.fromEntries(found), {
    "1000 mysql login salt": salt.toString("hex"), "1001 ssh key exchange cookie": Buffer.from("0123456789abcdef").toString("hex"),
    "1002 greeting nonce": "Zm9vYmFyYmF6", "1003 redis new password": "ab".repeat(32),
  });
});

test("TLS shows what the server chose, and the site behind it", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "tls-")), key = join(dir, "key"), cert = join(dir, "cert");
  if (spawnSync("openssl", ["req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-keyout", key, "-out", cert, "-subj", "/CN=localhost", "-days", "2"], { env: { ...process.env, MSYS_NO_PATHCONV: "1" } }).status !== 0) return t.skip("there is no openssl here");
  for (const maxVersion of ["TLSv1.3", "TLSv1.2"]) {
    const site = https.createServer({ key: readFileSync(key), cert: readFileSync(cert), maxVersion }, (_, a) => a.setHeader("x-id", randomUUID()).end("hello"));
    const [one, two] = await ask(await machine(t, site));
    for (const name of ["random", ...(maxVersion === "TLSv1.3" ? ["public key"] : []), "header x-id"]) assert.ok(one.get(`1000 tls ${name}`) && one.get(`1000 tls ${name}`) !== two.get(`1000 tls ${name}`), `${maxVersion} ${name}`);
    assert.match(one.get("1000 tls random"), /^[0-9a-f]{64}$/);
  }
});

test("a server that is still starting is asked again", async (t) => {
  let asked = 0;
  const site = http.createServer((_, a) => a.writeHead(asked++ < 1 ? 503 : 200, { "x-id": randomUUID() }).end("soon"));
  const of = anyPort(await machine(t, site));
  await assert.rejects(of("m"), /nothing that this knows/);
});

test("a port that opens after another is waited for", async (t) => {
  const greets = () => net.createServer((s) => { s.on("error", () => {}); s.write(`INFO {"nonce":"n1x${randomUUID()}"}\r\n`); }); // never like a word and a number
  const client = await machine(t, greets(), greets()), read = client.machine.fs.read, later = Date.now() + 1500, said = [];
  client.machine.fs.read = async (...of) => Buffer.from((await read(...of)).toString().split("\n").slice(0, Date.now() < later ? 1 : 2).join("\n"));
  const of = anyPort(client, (doors) => said.push(doors), 4000);
  for (let i = 0; ; i++) try { assert.equal((await of("m")).size, 2); break; } catch (error) { if (i > 6 || !/still opening/.test(error.message)) throw error; }
  assert.deepEqual(said, ["port 1000 (greeting), port 1001 (greeting)"]);
});

test("the values in a page that have a name", () => {
  assert.deepEqual(named(`<html><head><meta content='tok-1234567' name="csrf-token"><script nonce="abcDEF123456">window.app = { "bootId": "f00dfeedbeef", n: 5 }; var key = 'k-99887766';</script>
    <style>@font-face { font-family: "Inter"; src: url(/x-Zx81kQ.woff2) }</style></head><body data-id="d-12345678"><input value="again" name="q"></body></html>`),
  { "field csrf-token": "tok-1234567", nonce: "abcDEF123456", "data-id": "d-12345678", "field q": "again", "script bootId": "f00dfeedbeef", "script key": "k-99887766" });
});

test("bytes that are no ServerHello say nothing", () => {
  for (const bytes of [Buffer.from("HTTP/1.1 400 Bad Request\r\n\r\n"), Buffer.alloc(0), Buffer.from([22, 3, 3, 0, 80, 1]), Buffer.from([21, 3, 3, 0, 2, 2, 40])]) assert.deepEqual(hello(bytes), {});
});

test("where nothing answers it says so", async (t) => {
  await assert.rejects(ask(await machine(t, net.createServer((s) => { s.on("error", () => {}); s.end(); }))), /say with --ask/);
  await assert.rejects(anyPort({ machine: { fs: { read: async () => { throw new Error("no such machine"); } } } })("m"), /cannot be read: no such machine/);
});
