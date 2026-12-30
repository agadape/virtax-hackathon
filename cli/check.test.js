import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { compare, values } from "./compare.js";
import { within } from "./guard.js";
import { subject } from "./programs.js";
import { table } from "./table.js";

const say = (...answers) => answers.map((a) => new Map(Object.entries(a)));

test("the same new value in two copies is copied", () => {
  const found = compare(say({ id: "aaaaaaaa1" }), [say({ id: "bbbbbbbb1" }), say({ id: "cccccccc1" }), say({ id: "cccccccc1" })], say({ id: "dddddddd1" }));
  assert.deepEqual(found, { id: { verdict: "copied", example: "cccccccc1", machines: 2 } });
});

test("values of every machine's own are its own", () => {
  const found = compare(say({ id: "aaaaaaaa1" }), [say({ id: "bbbbbbbb1" }), say({ id: "cccccccc1" })], say({ id: "dddddddd1" }));
  assert.deepEqual(found, { id: { verdict: "own" } });
});

test("a value from before the snapshot is shared, unless a fresh machine has it too", () => {
  const same = { secret: "aaaaaaaa1", version: "version-1.2.3" };
  const found = compare(say(same), [say(same), say(same)], say({ secret: "bbbbbbbb1", version: "version-1.2.3" }));
  assert.deepEqual(found, { secret: { verdict: "shared", example: "aaaaaaaa1", machines: 2 } });
});

test("counters and dates say nothing", () => {
  const found = compare(say({ n: "1", day: "2026-12-23" }), [say({ n: "2", day: "2026-12-24" }), say({ n: "2", day: "2026-12-24" })], say({ n: "1", day: "2026-12-23" }));
  assert.deepEqual(found, {});
});

test("an answer is JSON or words", () => {
  assert.deepEqual([...values('{"a":{"b":1},"c":["x"]}')], [["a.b", "1"], ["c.0", "x"]]);
  assert.deepEqual([...values("token abc\n")], [["after a value", "token"], ["after token", "abc"]]);
  assert.deepEqual([...values("abc\n")], [["answer", "abc"]]);
  assert.equal(values('0{"sid":"IUeNPpLy_ltV1dGxAAAA","upgrades":["websocket"]}').get("after sid"), "IUeNPpLy_ltV1dGxAAAA");
});

test("a plain runtime image is given a program, any other is asked at its ports", () => {
  assert.match(subject("docker.io/library/node:22-alpine").env.PROGRAM, /randomUUID/);
  assert.deepEqual(subject("my/shop:1", { command: "x" }), { image: "docker.io/my/shop:1", command: ["sh", "-c", "x"] });
  assert.deepEqual(subject("mysql:8.4", { ports: true }), { image: "docker.io/library/mysql:8.4", env: { MYSQL_ALLOW_EMPTY_PASSWORD: "1" } });
  assert.deepEqual(subject("my/shop:1", { ask: "true" }), { image: "docker.io/my/shop:1", ask: "true" });
});

test("a popular program is known by its image, unless a question is given", () => {
  assert.match(subject("redis:8-alpine").ask, /acl genpass/);
  assert.equal(subject("ghcr.io/etherpad/etherpad:3").env, undefined);
  assert.deepEqual(subject("mysql:8.4").env, { MYSQL_ALLOW_EMPTY_PASSWORD: "1" });
  assert.equal(subject("redis", { ask: "true" }).ask, "true");
  assert.equal(subject("my/redis-commander:1").ask, undefined);
});

test("short names of images are those of Docker's Hub", () => {
  const names = { "node:26": "docker.io/library/node:26", "oven/bun:1": "docker.io/oven/bun:1", "localhost:5000/shop:1": "localhost:5000/shop:1", "ghcr.io/me/shop": "ghcr.io/me/shop" };
  for (const [short, name] of Object.entries(names)) assert.equal(subject(short, { ask: "true" }).image, name);
});

test("the table has a line for each value, and what the agent said", () => {
  const own = { verdict: "own" }, copied = { verdict: "copied" };
  assert.deepEqual(table({ image: "node:26", alone: { values: { id: copied } }, guarded: { state: "partial", values: { id: own }, warnings: ["careful"] } }), [
    "node:26                     virtax alone              with forkaudit",
    "  id                        COPIED                    its own",
    "  ! careful",
  ]);
  const many = ["process 7 (a): x", "process 9 (a): x", "process 9 (b): x", "careful"];
  assert.deepEqual(table({ image: "node:26", alone: { values: {} }, guarded: { state: "partial", values: {}, warnings: many } }).slice(1), ["  ! 3 processes (a, b): x", "  ! careful"]);
  assert.match(table({ image: "bun:1", alone: { values: { id: copied } }, guarded: { state: "refused", values: {}, refusals: ["no"] } })[1], /COPIED +does not run/);
  assert.match(table({ image: "shop:1", alone: { values: { id: copied } }, guarded: { state: "protected", values: { id: copied } } })[2], /said nothing of id/);
});

test("what does not end is given up, and said", async () => {
  await assert.rejects(within(0.01, "to start a machine", new Promise(() => {})), /to start a machine took longer than 0.01 seconds/);
  assert.equal(await within(5, "it", Promise.resolve(7)), 7);
});

test("what is kept of a check can be compared again", () => {
  const answers = (...ids) => ids.map((id) => ({ id })), old = answers("aaaaaaaa1"), afresh = answers("dddddddd1");
  const alone = { state: "alone", values: { id: { verdict: "copied" } }, answers: { before: old, source: answers("bbbbbbbb1", "cccccccc1"), copies: [answers("bbbbbbbb1", "eeeeeeee1")], afresh } };
  const guarded = { state: "protected", values: { id: { verdict: "own" } }, answers: { before: old, source: answers("bbbbbbbb1"), copies: [answers("ffffffff1")], afresh } };
  const verify = (found) => {
    const file = join(mkdtempSync(join(tmpdir(), "kept-")), "one.jsonl");
    writeFileSync(file, `${JSON.stringify({ image: "x", ...found })}\n`);
    return spawnSync(process.execPath, [fileURLToPath(new URL("../evidence/verify.mjs", import.meta.url)), file], { encoding: "utf8" });
  };
  const right = verify({ alone, guarded });
  assert.match(right.stdout, /virtax alone 1 of 3 values were copied, with forkaudit 0 of 2/);
  assert.equal(right.status, 0);
  assert.equal(verify({ alone, guarded: { ...guarded, answers: alone.answers } }).status, 1);
});
