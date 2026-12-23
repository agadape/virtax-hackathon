import assert from "node:assert/strict";
import test from "node:test";
import { compare, values } from "./compare.js";
import { subject } from "./programs.js";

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
  assert.deepEqual([...values("token abc\n")], [["word 1", "token"], ["word 2", "abc"]]);
});

test("a plain runtime image needs no question, any other does", () => {
  assert.match(subject("docker.io/library/node:22-alpine").env.PROGRAM, /randomUUID/);
  assert.throws(() => subject("my/shop:1"), /--ask/);
  assert.deepEqual(subject("my/shop:1", { ask: "true" }), { image: "my/shop:1", ask: "true" });
});
