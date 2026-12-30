// What to ask a machine when nobody says it: whatever answers at its ports. That goes
// through virtax's tunnels, so the image needs no tool for it and the machine no network.
import http from "node:http";
import { Duplex } from "node:stream";
import tls from "node:tls";
import { values } from "./compare.js";
import { within } from "./guard.js";

const LONG = 10, MOST = 8; // seconds for one answer, and how many ports

/** One of virtax's tunnels as a stream of Node's. `seen` is told all that comes. */
async function dial(client, machine, port, seen = () => {}) {
  const far = await within(LONG, `port ${port}`, client.machine.tunnel(machine, port));
  const near = new Duplex({
    read() {},
    write: (bytes, _, done) => { far.write(bytes).then(() => done(), done); },
    final: (done) => { far.end().then(() => done(), done); },
    destroy: (error, done) => { far.close().catch(() => {}); done(error); },
  });
  near.on("error", () => {}); // whoever reads learns that it closed
  (async () => {
    try { for await (const bytes of far.output) { seen(Buffer.from(bytes)); near.push(Buffer.from(bytes)); } } catch { /* it closed */ }
    near.push(null);
  })();
  return near;
}

/** What comes by itself, or once something was sent, until there is enough of it or `ms` have gone. */
function hear(stream, enough, ms) {
  return new Promise((done) => {
    let all = Buffer.alloc(0);
    const end = () => { clearTimeout(late); stream.destroy(); done(all); }, late = setTimeout(end, ms);
    stream.on("data", (some) => { all = Buffer.concat([all, some]); if (enough(all)) end(); });
    stream.on("end", end); stream.on("close", end);
  });
}

/** The numbers that a TLS server chose, from the first bytes it sent: they are not encrypted. */
export function hello(bytes) {
  const found = {}, retry = "cf21ad74e59a6111be1d8c021e65b891c2a211167abb8c5e079e09e2c8a8339c"; // no random, but "ask again"
  for (let at = 0; at + 5 <= bytes.length && bytes[at] === 22; at += 5 + bytes.readUInt16BE(at + 3)) {
    const m = bytes.subarray(at + 5, at + 5 + bytes.readUInt16BE(at + 3));
    if (m[0] !== 2 || m.length < 42) continue; // no ServerHello
    const random = m.subarray(6, 38).toString("hex");
    if (random === retry) continue;
    found.random = random;
    let x = 39 + m[38] + 3; // after the session's id, the cipher and the compression
    for (x += 2; x + 4 <= m.length; x += 4 + m.readUInt16BE(x + 2)) if (m.readUInt16BE(x) === 51 && x + 8 < m.length) found["public key"] = m.subarray(x + 8, x + 4 + m.readUInt16BE(x + 2)).toString("hex");
  }
  return found;
}

/** A page: what it is and what came with it. */
function get(stream, port, path, cookies) {
  return new Promise((done, fail) => {
    const headers = { host: `127.0.0.1:${port}`, accept: "text/html, application/json, */*", connection: "close", ...(cookies.size ? { cookie: [...cookies].map((c) => c.join("=")).join("; ") } : {}) };
    const late = setTimeout(() => stream.destroy(new Error("late")), LONG * 1000), ended = (say) => (x) => { clearTimeout(late); stream.destroy(); say(x); };
    const asked = http.request({ createConnection: () => stream, path, headers }, (answer) => {
      const parts = []; let size = 0;
      const all = () => ended(done)({ answer, body: Buffer.concat(parts).toString() });
      answer.on("data", (some) => { parts.push(some); if ((size += some.length) > 1 << 18) all(); });
      answer.on("end", all); answer.on("error", all);
    });
    asked.on("error", ended(fail)); asked.end();
  });
}

/** The values in a page that have a name there: those of its fields, its scripts and its attributes. */
export function named(page) {
  const found = {}, add = (name, value) => { if (value.length < 400 && !Object.values(found).includes(value)) found[name] ??= value; };
  for (const [tag] of page.matchAll(/<(?:input|meta|script|style|form|body|html|div)\b[^>]*>/gi)) {
    const of = Object.fromEntries([...tag.matchAll(/([\w:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g)].map(([, name, a, b]) => [name.toLowerCase(), a ?? b]));
    const value = of.value ?? of.content, name = of.name ?? of.property ?? of.id;
    if (value && name) add(`field ${name}`, value);
    for (const [key, v] of Object.entries(of)) if (key === "nonce" || key.startsWith("data-")) add(key, v);
  }
  const scripts = [...page.matchAll(/<script\b[^>]*>([^]*?)<\/script/gi)].map(([, code]) => code).join("\n");
  for (const [, name, value] of scripts.matchAll(/["']?([\w$-]{2,40})["']?\s*[:=]\s*["']([^"'<>\s]{8,})["']/g)) add(`script ${name}`, value);
  return found;
}

/** What a site gives a new visitor at a page, or at the one it sends them to. Nothing while it says that it is not ready. */
async function page(open, port, path) {
  const found = {}, cookies = new Map();
  for (let hops = 0; hops < 5; hops++) {
    const { answer, body } = await get(await open(), port, path, cookies), here = `http://127.0.0.1:${port}${path}`;
    if (answer.statusCode >= 500) return;
    for (const [name, value] of Object.entries(answer.headers)) if (!["set-cookie", "date", "location", "content-length", "link"].includes(name)) found[`header ${name}`] = String(value);
    for (const cookie of answer.headers["set-cookie"] ?? []) {
      const [, name, value] = /^\s*([^=;]+)=([^;]*)/.exec(cookie) ?? [];
      if (name) { cookies.set(name, value); found[`cookie ${name.replace(/[a-z0-9]{8,}/gi, (part) => (/\d/.test(part) ? "*" : part))}`] = decode(value).replace(/[^\w+/=~.-]/g, "."); }
    }
    const to = answer.statusCode >= 300 && answer.statusCode < 400 && answer.headers.location;
    const next = to && URL.canParse(to, here) && new URL(to, here);
    if (next && next.hostname === "127.0.0.1" && next.port === new URL(here).port) { path = next.pathname + next.search; continue; }
    const inside = /<(!doctype|html|head|body)\b/i.test(body) ? named(body) : Object.fromEntries([...values(body)].slice(0, 100));
    return { missing: answer.statusCode >= 400, found: { ...inside, ...found } };
  }
  return { found };
}

/** What a site gives at its first page, where people usually log in, and as a new session of socket.io. */
async function visit(open, port) {
  const first = await page(open, port, "/");
  if (!first) return;
  const more = await Promise.all(["/login", "/socket.io/?EIO=4&transport=polling"].map((path) => page(open, port, path).catch(() => undefined)));
  const all = { ...first.found };
  // One that answers alike everywhere has no such page.
  for (const [i, one] of more.entries()) if (one && !one.missing && Object.keys(one.found).some((name) => !(name in first.found))) for (const [name, value] of Object.entries(one.found)) if (!Object.values(all).includes(value)) all[`${["login", "socket.io"][i]} ${name}`] = value;
  return all;
}
const decode = (text) => { try { return decodeURIComponent(text); } catch { return text; } };

/** How to ask each kind of server for something new. Each answers with nothing if it is of another kind. */
const kinds = {
  async ssh(open) {
    const stream = await open();
    stream.write("SSH-2.0-forkaudit\r\n");
    const all = await hear(stream, (b) => cookie(b), 3000), found = cookie(all);
    return found && { "key exchange cookie": found };
  },
  async mysql(open) {
    const b = await hear(await open(), (all) => all.length > 4 && all.length >= 4 + all.readUIntLE(0, 3), 3000);
    if (b.length < 40 || b[3] !== 0 || b[4] !== 10) return;
    const at = b.indexOf(0, 5) + 5; // after the version and the number of the thread
    return { "login salt": Buffer.concat([b.subarray(at, at + 8), b.subarray(at + 27, at + 39)]).toString("hex") };
  },
  async greeting(open) {
    const text = (await hear(await open(), (all) => all.includes(10), 700)).toString("latin1");
    return /^[\x20-\x7e\s]+$/.test(text) ? Object.fromEntries(values(text.slice(Math.max(0, text.indexOf("{"))))) : undefined;
  },
  async tls(open, port) {
    let first = Buffer.alloc(0);
    const greet = async () => {
      const raw = await open((some) => { if (first.length < 1 << 14) first = Buffer.concat([first, some]); });
      const stream = tls.connect({ socket: raw, rejectUnauthorized: false, servername: "localhost" });
      stream.on("error", () => {});
      await new Promise((done) => { const late = setTimeout(done, 4000); for (const end of ["secureConnect", "error", "close"]) stream.once(end, () => { clearTimeout(late); done(); }); });
      return stream;
    };
    const stream = await greet(), found = hello(first);
    stream.destroy();
    return found.random && { ...found, ...(await visit(greet, port).catch(() => ({}))) };
  },
  http: (open, port) => visit(open, port),
  async redis(open) {
    const stream = await open();
    stream.write("ACL GENPASS\r\n");
    const [, password] = /^\$64\r\n([0-9a-f]{64})/.exec((await hear(stream, (all) => all.length > 69 || all[0] === 45, 2000)).toString()) ?? [];
    return password && { "new password": password };
  },
};

/** Which kinds a server may be that begins like this, or that says nothing before it is asked. */
function speaks(first) {
  if (!first.length) return ["tls", "http", "redis"];
  return first.subarray(0, 4).toString() === "SSH-" ? ["ssh"] : first[3] === 0 && first[4] === 10 ? ["mysql"] : ["greeting"];
}

/** The cookie in the first packet after an SSH server's name. */
function cookie(b) {
  const at = b.indexOf("\n") + 1;
  return b.subarray(0, 4).toString() === "SSH-" && at && b.length >= at + 22 && b[at + 5] === 20 ? b.subarray(at + 6, at + 22).toString("hex") : undefined;
}

/** The ports that something listens at, from what Linux says of its connections. */
export const listening = (text) => [...new Set([...text.matchAll(/^\s*\d+: [0-9A-F]+:([0-9A-F]{4}) [0-9A-F]+:0000 0A /gm)].map(([, port]) => parseInt(port, 16)))].sort((a, b) => a - b);

// A number, or a word and a number, may be a count or how long something took.
const counts = (v) => (/^[\d.:+-]+$/.test(v) && v.replace(/\D/g, "").length < 14) || /^[A-Za-z_.:/-]*\d{1,13}$/.test(v);

/**
 * Asks machines of one image at the ports that the first of them has, once it opens no
 * more of them. It throws while one does not answer, so whoever asks tries again.
 */
export function anyPort(client, say = () => {}, patience = 15_000) {
  let doors, since, before = "";
  const ask = async (kind, machine, port) => {
    const found = await within(5 * LONG, `port ${port}`, kinds[kind]((seen) => dial(client, machine, port, seen), port)).catch(() => undefined);
    return found && Object.entries(found).filter(([, v]) => v && !counts(v)).map(([name, v]) => [`${port} ${kind} ${name}`, v]);
  };
  const find = async (machine) => {
    // /proc/net would be that of whoever reads it, and the first process is the program. There may be no IPv6.
    const said = await Promise.allSettled(["tcp", "tcp6"].map((of) => within(LONG, "to read its ports", client.machine.fs.read(machine, `/proc/1/net/${of}`))));
    if (said.every((one) => one.reason)) throw new Error(`its ports cannot be read: ${said[0].reason.message}`);
    // Those from 32768 on are given out by chance, and are others in another machine.
    const ports = listening(said.map((one) => Buffer.from(one.value ?? "").toString()).join("\n")).filter((port) => port < 32768);
    const found = await Promise.all(ports.map(async (port) => {
      const first = await dial(client, machine, port).then((stream) => hear(stream, (all) => all.length > 5, 700), () => undefined);
      if (first) for (const kind of speaks(first)) if (await ask(kind, machine, port)) return [kind, port];
    }));
    return found.filter(Boolean).slice(0, MOST);
  };
  return async (machine) => {
    if (!doors) {
      const now = await find(machine);
      if (JSON.stringify(now) !== before) { before = JSON.stringify(now); since = Date.now(); }
      if (!now.length) throw new Error("nothing that this knows answers at a port, so say with --ask what to ask it");
      // One port may be open long before the next: Gitea's SSH is, before its pages.
      if (Date.now() - since < patience) { await new Promise((done) => setTimeout(done, Math.min(3000, patience))); throw new Error("it was still opening ports"); }
      doors = now;
      say(doors.map(([kind, port]) => `port ${port} (${kind})`).join(", "));
    }
    const all = await Promise.all(doors.map(([kind, port]) => ask(kind, machine, port))), silent = doors.filter((_, i) => !all[i]);
    if (silent.length) throw new Error(`port ${silent.map(([, port]) => port).join(", ")} does not answer`);
    return new Map(all.flat());
  };
}
