// What the checker found, for people.
const words = { own: "its own", copied: "COPIED", shared: "from before the snapshot", refused: "does not run" };

/** What was said of several processes in the same words, once. */
function gather(all) {
  const said = new Map();
  for (const one of all) {
    const [, pid, name, words] = /^process (\d+)(?: \((.*?)\))?(.*)$/s.exec(one) ?? [, "", "", one];
    said.set(words, [...(said.get(words) ?? []), { pid, name }]);
  }
  return [...said].map(([words, of]) => {
    if (!of[0].pid) return words;
    const names = [...new Set(of.map(({ name }) => name).filter(Boolean))], more = names.length > 3 ? ` and ${names.length - 2} more` : "";
    const who = names.length ? ` (${names.slice(0, more ? 2 : 3).join(", ")}${more})` : "";
    return `${of.length > 1 ? `${of.length} processes` : `process ${of[0].pid}`}${who}${words}`;
  });
}

/** The lines about one image: whose each value is, without the agent and with it. */
export function table({ image, alone, guarded }) {
  const names = [...new Set([alone, guarded].flatMap((found) => Object.keys(found?.values ?? {})))];
  const wide = Math.max(28, ...[image, ...names].map((name) => name.length + 4));
  const row = (...cells) => cells.map((c, i) => String(c ?? "").padEnd([wide, 26, 0][i])).join("").trimEnd();
  const missed = guarded?.state === "protected" ? names.filter((name) => guarded.values[name]?.verdict === "copied") : [];
  return [
    row(image, "virtax alone", guarded && "with forkaudit"),
    ...names.map((name) => row(`  ${name}`, words[alone.values[name]?.verdict], words[guarded?.state === "refused" ? "refused" : guarded?.values[name]?.verdict])),
    ...gather([...(guarded?.refusals ?? []), ...(guarded?.warnings ?? [])]).map((said) => `  ! ${said}`),
    ...(guarded?.state === "ended" ? ["  ! the program was started anew in each copy, and has there only what was on its disk"] : []),
    ...(missed.length ? [`  ! the agent said nothing of ${missed.join(", ")}: it does not know what makes them`] : []),
  ];
}
