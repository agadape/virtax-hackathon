// What the checker found, for people.
const words = { own: "its own", copied: "COPIED", shared: "from before the snapshot", refused: "does not run" };

/** The lines about one image: whose each value is, without the agent and with it. */
export function table({ image, alone, guarded }) {
  const row = (...cells) => cells.map((c, i) => String(c ?? "").padEnd([28, 26, 0][i])).join("").trimEnd();
  const names = [...new Set([alone, guarded].flatMap((found) => Object.keys(found?.values ?? {})))];
  const missed = guarded?.state === "protected" ? names.filter((name) => guarded.values[name]?.verdict === "copied") : [];
  return [
    row(image, "virtax alone", guarded && "with forkaudit"),
    ...names.map((name) => row(`  ${name}`, words[alone.values[name]?.verdict], words[guarded?.state === "refused" ? "refused" : guarded?.values[name]?.verdict])),
    ...[...(guarded?.refusals ?? []), ...(guarded?.warnings ?? [])].map((said) => `  ! ${said}`),
    ...(missed.length ? [`  ! the agent said nothing of ${missed.join(", ")}: it does not know what makes them`] : []),
  ];
}
