const numbers = new Intl.NumberFormat("en-US");

/** Formats an integer count with US thousands separators, e.g. "1,284". */
export function formatCount(value: number): string {
  return numbers.format(value);
}

/**
 * A count for the navigation pill, which has no room for more than three
 * digits. Text for screen readers must carry the exact count beside it.
 */
export function formatPill(value: number): string {
  return value > 999 ? "999+" : formatCount(value);
}
