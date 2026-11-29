/**
 * Whether two sentences say the same thing, so a panel says it once: equal once case, spaces and the
 * final full stop are set aside; one inside the other ("the change is High risk" inside "…because the
 * change is High risk"); or most of their words shared (MACH's summary and its reason often restate
 * each other in other order). Pure.
 */
const norm = (s: string): string => s.toLowerCase().replace(/\s+/g, " ").replace(/[.\s]+$/, "").trim();
const wordsOf = (s: string): Set<string> => new Set(norm(s).split(/[^a-z0-9'/-]+/).filter(Boolean));

export function saysSame(a: string | null | undefined, b: string | null | undefined): boolean {
  if (!a || !b) return false;
  const x = norm(a);
  const y = norm(b);
  if (!x || !y) return false;
  if (x === y || x.includes(y) || y.includes(x)) return true;
  const wa = wordsOf(x);
  const wb = wordsOf(y);
  let shared = 0;
  for (const w of wa) if (wb.has(w)) shared += 1;
  const union = wa.size + wb.size - shared;
  // Or the shorter sentence is nearly all inside the longer one ("Approved; the settings leave merging to a person"
  // inside "Approved. The branch … is ready to merge; the settings leave merging it to a person").
  const shorter = Math.min(wa.size, wb.size);
  return union > 0 && (shared / union >= 0.55 || (shorter >= 5 && shared / shorter >= 0.75));
}

/** The sentences of `items` that say something none of `said` (nor an earlier item) says, in order. */
export function notSaid<T>(items: readonly T[], said: readonly (string | null | undefined)[], text: (item: T) => string): T[] {
  const out: T[] = [];
  const seen = [...said.filter((s): s is string => Boolean(s))];
  for (const item of items) {
    const t = text(item);
    if (!t.trim() || seen.some((s) => saysSame(s, t))) continue;
    out.push(item);
    seen.push(t);
  }
  return out;
}
