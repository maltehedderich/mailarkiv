const numbers = new Intl.NumberFormat("en-US");

/** Formats an integer count with US thousands separators, e.g. "1,284". */
export function formatCount(value: number): string {
  return numbers.format(value);
}
