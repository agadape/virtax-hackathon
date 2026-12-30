// Compares again, from the answers alone, what copies of machines had in common, and
// shares no code with the checker. The answers are what `forkaudit check --keep` wrote
// on GitHub's runners. A value counts as copied if two machines gave it after the
// snapshot, and the first had not given it before.
// usage: node evidence/verify.mjs [file]...   with Node 22 or later, and nothing else
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

const here = import.meta.dirname;
const files = process.argv.length > 2 ? process.argv.slice(2) : readdirSync(here).filter((f) => f.endsWith(".jsonl") && f !== "survey.jsonl").map((f) => join(here, f));
const chance = (v) => v.length >= 8 && !/\s/.test(v) && !/^\d{1,13}$/.test(v) && !/^\d{4}-\d\d-\d\d/.test(v); // no counter, no date

/** For each kind of value: how many were given after the snapshot, and how many of them by more than one machine. */
function count({ before, source, copies }) {
  const kinds = {}, names = new Set([source, ...copies].flat().flatMap(Object.keys));
  for (const name of names) {
    const old = new Set(before.map((a) => a[name])), by = new Map();
    [source, ...copies].forEach((answers, machine) => {
      for (const v of answers.map((a) => a[name])) if (v && chance(v) && !old.has(v)) by.set(v, (by.get(v) ?? new Set()).add(machine));
    });
    if (by.size) kinds[name] = { given: by.size, copied: [...by.values()].filter((machines) => machines.size > 1).length };
  }
  return kinds;
}

let wrong = 0;
const total = { images: 0, alone: 0, copied: 0, guarded: 0, still: 0 };
for (const file of files) {
  console.log(`\n${file}`);
  for (const line of readFileSync(file, "utf8").trim().split("\n")) {
    const { image, alone, guarded } = JSON.parse(line), without = count(alone.answers), given = guarded ? count(guarded.answers) : {};
    total.images++;
    console.log(`  ${image}${guarded ? `  (the agent said ${guarded.state})` : ""}`);
    for (const name of new Set([...Object.keys(without), ...Object.keys(given)])) {
      const a = without[name], g = given[name], say = (n) => (n ? `${n.copied} of ${n.given} copied` : "-");
      console.log(`    ${name.padEnd(34)} virtax alone ${say(a).padEnd(20)} with forkaudit ${guarded?.state === "refused" ? "does not run" : say(g)}`);
      total.alone += a?.given ?? 0; total.copied += a?.copied ?? 0; total.guarded += g?.given ?? 0; total.still += g?.copied ?? 0;
      const lied = (n, found) => n && found.values[name] && (n.copied > 0) !== (found.values[name].verdict === "copied");
      if (lied(a, alone) || lied(g, guarded)) { wrong++; console.log("      ! the checker said something else"); }
      if (g?.copied && guarded.state === "protected") { wrong++; console.log("      ! and the agent said nothing of it"); }
    }
  }
}
console.log(`\n${total.images} images. With virtax alone ${total.copied} of ${total.alone} values were copied, with forkaudit ${total.still} of ${total.guarded}.`);
if (!total.images) { console.log("There are no answers here."); process.exit(1); }
console.log(wrong ? `${wrong} things are not as they were said to be.` : "All of it is as the checker and the agent said.");
process.exit(wrong ? 1 : 0);
