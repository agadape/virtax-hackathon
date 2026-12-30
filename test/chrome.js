// Runs the Chromium of this image, takes values from a page, from a worker of its own
// and from new frames, writes them to /tmp/ticks as app.js does, and gives new ones to
// whoever asks at :8080.
process.removeAllListeners("warning"); // to an older Node globSync is new
const { spawn } = require("node:child_process"), fs = require("node:fs"), http = require("node:http");
const [bin] = [process.env.HOME + "/.cache/puppeteer/chrome-headless-shell/*/*/chrome-headless-shell", "/ms-playwright/chromium_headless_shell-*/*/{chrome-headless-shell,headless_shell}", "/headless-shell/headless-shell"].flatMap((p) => fs.globSync(p));
const make = `
  const hex = (b) => [...new Uint8Array(b)].map((n) => n.toString(16).padStart(2, "0")).join("");
  const values = async (name, now) => {
    const key = await crypto.subtle.generateKey({ name: "AES-GCM", length: 256 }, true, ["encrypt", "decrypt"]);
    const pair = await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["sign"]);
    const iv = crypto.getRandomValues(new Uint8Array(12)), data = new Uint8Array(4096).map((_, i) => i);
    const back = new Uint8Array(await crypto.subtle.decrypt({ name: "AES-GCM", iv }, key, await crypto.subtle.encrypt({ name: "AES-GCM", iv }, key, data)));
    return [
      "randomUUID " + crypto.randomUUID(), "getRandomValues " + hex(crypto.getRandomValues(new Uint8Array(16))), "manyValues " + hex(crypto.getRandomValues(new Uint8Array(1000))),
      "aesKey " + hex(await crypto.subtle.exportKey("raw", key)), "ecKey " + (await crypto.subtle.exportKey("jwk", pair.privateKey)).d,
      "Math.random " + Math.random() + "-" + Math.random(), "data " + (back.every((n, i) => n === data[i]) ? "whole" : "broken"),
    ].map((line) => name + "." + line + " " + now + "\\n").join("");
  };`;
const page = `<!doctype html><script>${make}
  const work = new Worker(URL.createObjectURL(new Blob([${JSON.stringify(make)} + "onmessage = async ({ data }) => postMessage([data, await values('worker', data)]);"])));
  const frame = () => { const f = document.createElement("iframe"); document.body.append(f); const n = f.contentWindow.Math.random() + "-" + f.contentWindow.Math.random(); f.remove(); return n; };
  window.all = async (now, frames) => { // two may ask at the same time
    const other = new Promise((done) => work.addEventListener("message", function own({ data }) { if (data[0] === now) { work.removeEventListener("message", own); done(data[1]); } }));
    work.postMessage(now);
    return (await values("page", now)) + (await other) + (now % 10 && !frames ? "" : "page.Math.random-of-a-new-frame " + frame() + " " + now + "\\n");
  };</script><body>`;
http.createServer((_, r) => { r.setHeader("content-type", "text/html"); r.end(page); }).listen(8081, "127.0.0.1");
const browser = spawn(bin, ["--headless", "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage", "--remote-debugging-port=9222", "--user-data-dir=/tmp/profile", "--enable-logging=stderr", "http://127.0.0.1:8081/"], { stdio: ["ignore", "ignore", fs.openSync("/tmp/browser", "a")] });
const end = (...why) => { console.error(...why, "\n" + fs.readFileSync("/tmp/browser", "utf8").slice(-3000)); process.exit(1); };
browser.on("exit", (code, signal) => end("the browser ended with", code, signal));
const rest = (ms) => new Promise((done) => setTimeout(done, ms));
(async () => {
  let found;
  for (; !found; await rest(300)) try { found = (await (await fetch("http://127.0.0.1:9222/json")).json()).find((p) => p.url.includes("8081")); } catch {}
  const socket = new WebSocket(found.webSocketDebuggerUrl), waits = new Map();
  await new Promise((done) => (socket.onopen = done));
  socket.onmessage = ({ data }) => { const { id, result, method, params } = JSON.parse(data); if (method?.startsWith("Inspector.")) end("the page:", method, JSON.stringify(params)); waits.get(id)?.(result); waits.delete(id); };
  socket.onclose = () => end("the page is gone");
  socket.send(JSON.stringify({ id: 0, method: "Inspector.enable" }));
  let last = 0;
  const all = (frames = false) => new Promise((done) => {
    const id = ++last, late = setTimeout(() => end("the page has not answered for 60 s, to", id), 60000);
    waits.set(id, (r) => { clearTimeout(late); if (typeof r?.result?.value !== "string") end("the page says", JSON.stringify(r)); done(r.result.value); });
    socket.send(JSON.stringify({ id, method: "Runtime.evaluate", params: { expression: `all(${id}, ${frames})`, awaitPromise: true, returnByValue: true } }));
  });
  http.createServer(async (_, r) => r.end(await all(true))).listen(8080);
  for (;; await rest(+process.env.REST || 20)) {
    for (const who of ["page", "worker"]) fs.appendFileSync("/tmp/ticks", `${who}.begins ${Date.now()} ${last + 1}\n`);
    fs.appendFileSync("/tmp/ticks", await all());
  }
})();
