/**
 * A recorded spend in dollars, in the one format every view uses (the Floor, the Line and Analytics):
 * "$3,019.05", never "$3019.05" in one place and "$3,019.05" in another.
 */
export function dollars(usd: number): string {
  return `$${usd.toLocaleString("en-GB", { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}
