// Whose the values are that machines answered with.

/** An answer's values by name: those of JSON by their path, or the words of a text by the word before them. */
export function values(answer) {
  const found = new Map();
  const walk = (value, path) => {
    if (value && typeof value === "object") for (const [k, v] of Object.entries(value)) walk(v, path ? `${path}.${k}` : k);
    else found.set(path || "answer", String(value));
  };
  try { walk(JSON.parse(answer), ""); } catch {
    const words = answer.split(/[^\w+/=~.-]+/).filter(Boolean), times = {};
    if (words.length === 1) return found.set("answer", words[0]);
    words.forEach((word, i) => {
      const name = `after ${i && !random(words[i - 1]) ? words[i - 1] : "a value"}`, n = (times[name] = (times[name] ?? 0) + 1);
      found.set(n > 1 ? `${name} (${n})` : name, word);
    });
  }
  return found;
}

// A counter or a date that copies have in common is no fault: only what could
// not be the same by chance counts.
const random = (v) => /^[\w+/=~.-]{8,}$/.test(v) && !/^\d{1,13}$/.test(v) && !/^\d{4}-\d\d-\d\d/.test(v);

/**
 * Says of each value whose it is: "own", every machine's; "copied", made after
 * the snapshot and yet the same in several; "shared", made before the snapshot,
 * and so the same in every copy, but another in a machine started afresh.
 * `after` has the answers of each machine; what is the same everywhere is left out.
 */
export function compare(before, after, fresh) {
  const verdicts = {};
  for (const name of new Set(after.flat().flatMap((a) => [...a.keys()]))) {
    const of = (answers) => new Set(answers.map((a) => a.get(name)).filter((v) => v !== undefined && random(v)));
    const old = of(before), afresh = of(fresh), owners = new Map();
    after.forEach((answers, machine) => of(answers).forEach((v) => old.has(v) || owners.set(v, [...(owners.get(v) ?? []), machine])));
    const copied = [...owners].filter(([, machines]) => machines.length > 1);
    if (copied.length) verdicts[name] = { verdict: "copied", example: copied[0][0], machines: copied[0][1].length };
    else if (owners.size) verdicts[name] = { verdict: "own" };
    else if (old.size && ![...old].some((v) => afresh.has(v))) verdicts[name] = { verdict: "shared", example: [...old][0], machines: after.length };
  }
  return verdicts;
}
