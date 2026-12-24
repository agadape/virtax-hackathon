import assert from "node:assert/strict";
import test from "node:test";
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

test("a plain runtime image needs no question, any other does", () => {
  assert.match(subject("docker.io/library/node:22-alpine").env.PROGRAM, /randomUUID/);
  assert.throws(() => subject("my/shop:1"), /--ask/);
  assert.deepEqual(subject("my/shop:1", { ask: "true" }), { image: "docker.io/my/shop:1", ask: "true" });
});

test("a popular program is known by its image, unless a question is given", () => {
  assert.match(subject("redis:8-alpine").ask, /acl genpass/);
  assert.equal(subject("ghcr.io/etherpad/etherpad:3").env, undefined);
  assert.deepEqual(subject("mysql:8.4").env, { MYSQL_ALLOW_EMPTY_PASSWORD: "1" });
  assert.equal(subject("redis", { ask: "true" }).ask, "true");
  assert.throws(() => subject("my/redis-commander:1"), /--ask/);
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
