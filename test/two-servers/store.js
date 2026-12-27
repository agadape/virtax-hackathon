// The storage that both workers share, as far as virtax needs S3: whole puts, ranges, and
// conditions on puts and deletes. It keeps all in memory and is for this test only.
//   KEY_ID=<the id of the key in cluster.toml> node store.js   beside its key.pem and cert.pem
const https = require("https"), fs = require("fs"), { randomBytes } = require("crypto");
const all = new Map(), KEY = process.env.KEY_ID, BUCKET = "pool";
const x = (s) => s.replace(/[<>&'"]/g, (c) => `&#${c.charCodeAt(0)};`);
const body = (q) => new Promise((ok, no) => { const p = []; q.on("data", (d) => p.push(d)).on("end", () => ok(Buffer.concat(p))).on("error", no); });
function unchunk(b) { const p = []; for (let i = 0; ;) { const e = b.indexOf("\r\n", i), n = parseInt(b.toString("latin1", i, e), 16); if (!n) return Buffer.concat(p); p.push(b.subarray(e + 2, e + 2 + n)); i = e + 4 + n; } }
const count = {};
https.createServer({ key: fs.readFileSync("key.pem"), cert: fs.readFileSync("cert.pem") }, async (q, a) => {
  const say = (code, kind, head = {}) => { count[`${q.method} ${code}`] = (count[`${q.method} ${code}`] || 0) + 1;
    a.writeHead(code, { "content-type": "application/xml", "x-amz-request-id": "1", ...head }); a.end(q.method === "HEAD" || !kind ? undefined : `<?xml version="1.0"?><Error><Code>${kind}</Code><Message>${kind}</Message></Error>`); };
  try {
    const u = new URL(q.url, "https://h"); let path = decodeURIComponent(u.pathname).slice(1);
    if (!(q.headers.authorization || "").includes(KEY)) { q.resume(); return say(403, "AccessDenied"); }
    if (!(q.headers.host || "").startsWith(BUCKET + ".")) { if (path.split("/")[0] !== BUCKET) { q.resume(); return say(404, "NoSuchBucket"); } path = path.slice(BUCKET.length + 1); }
    const im = q.headers["if-match"], inm = q.headers["if-none-match"];
    if (q.method === "PUT" && path) {
      let b = await body(q); if ((q.headers["content-encoding"] || "").includes("aws-chunked") || /^STREAMING/.test(q.headers["x-amz-content-sha256"] || "")) b = unchunk(b);
      const old = all.get(path);
      if (q.headers["x-amz-write-offset-bytes"]) return say(501, "NotImplemented");
      if (inm && old) return say(412, "PreconditionFailed");
      if (im && !old) return say(404, "NoSuchKey");
      if (im && im !== old.tag) return say(412, "PreconditionFailed");
      const tag = `"${randomBytes(16).toString("hex")}"`; all.set(path, { b, tag, at: new Date() }); return say(200, "", { etag: tag });
    }
    q.resume(); const o = all.get(path);
    if (q.method === "DELETE") { if (im && !o) return say(404, "NoSuchKey"); if (im && im !== o.tag) return say(412, "PreconditionFailed"); all.delete(path); return say(204); }
    if (!path) {
      const pre = u.searchParams.get("prefix") || "", max = +(u.searchParams.get("max-keys") || 1000), from = u.searchParams.get("continuation-token") || u.searchParams.get("start-after") || "";
      const keys = [...all.keys()].filter((k) => k.startsWith(pre) && k > from).sort(), some = keys.slice(0, max), more = keys.length > max;
      a.writeHead(200, { "content-type": "application/xml" });
      return a.end(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>${BUCKET}</Name><Prefix>${x(pre)}</Prefix><KeyCount>${some.length}</KeyCount><MaxKeys>${max}</MaxKeys><IsTruncated>${more}</IsTruncated>${more ? `<NextContinuationToken>${x(some.at(-1))}</NextContinuationToken>` : ""}${some.map((k) => { const v = all.get(k); return `<Contents><Key>${x(k)}</Key><LastModified>${v.at.toISOString()}</LastModified><ETag>${x(v.tag)}</ETag><Size>${v.b.length}</Size><StorageClass>STANDARD</StorageClass></Contents>`; }).join("")}</ListBucketResult>`);
    }
    if (!o) return say(404, "NoSuchKey");
    if (im && im !== o.tag) return say(412, "PreconditionFailed");
    const h = { etag: o.tag, "last-modified": o.at.toUTCString(), "accept-ranges": "bytes", "content-type": "application/octet-stream" }, r = /^bytes=(\d*)-(\d*)$/.exec(q.headers.range || "");
    let s = 0, e = o.b.length - 1, code = 200;
    if (r) { if (r[1] === "") s = Math.max(0, o.b.length - +r[2]); else { s = +r[1]; if (r[2]) e = Math.min(e, +r[2]); } if (s > e) return say(416, "InvalidRange"); code = 206; h["content-range"] = `bytes ${s}-${e}/${o.b.length}`; }
    h["content-length"] = e - s + 1; count[`${q.method} ${code}`] = (count[`${q.method} ${code}`] || 0) + 1; a.writeHead(code, h); a.end(q.method === "HEAD" ? undefined : o.b.subarray(s, e + 1));
  } catch (err) { console.log(q.method, q.url, err); if (!a.headersSent) say(500, "InternalError"); }
}).listen(9443, "10.200.0.1", () => console.log("ready"));
setInterval(() => console.log(all.size, "objects", ([...all.values()].reduce((n, o) => n + o.b.length, 0) / 1e6) | 0, "MB", JSON.stringify(count)), 30000);
