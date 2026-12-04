import { formatDay } from "#lib/format/time.js";

import type { SearchForm } from "./form.js";

/** The filters that take text, in the form's order. */
export type TextFilter = "from" | "to" | "subject" | "attachment";

export const TEXT_FILTERS: {
  key: TextFilter;
  label: string;
  hint: string | null;
}[] = [
  {
    key: "from",
    label: "From",
    hint: "A name, an address, or a domain such as example.com",
  },
  { key: "to", label: "To", hint: "Also matches Cc and Bcc" },
  { key: "subject", label: "Subject", hint: null },
  { key: "attachment", label: "Attachment name", hint: null },
];

/**
 * Under a field the server refused. The outcome line names every refused
 * field, but the open editor can cover it.
 */
export const REFUSED_PROBLEM = "Search couldn't use this. Change it and apply.";

/** A text filter's value as its chip shows it, or null when it is unset. */
export function textChip(value: string): string | null {
  const text = value.trim();
  return text === "" ? null : text;
}

/** A day from a date input, `2026-03-29`, as `29 Mar 2026`. */
function dayLabel(day: string): string {
  const [year, month, date] = day.split("-").map(Number);
  return formatDay(new Date(year, month - 1, date));
}

/**
 * The days as the Date chip shows them, both included, or null when neither
 * is set.
 */
export function dayChip(
  form: Pick<SearchForm, "firstDay" | "lastDay">,
): string | null {
  const { firstDay, lastDay } = form;
  if (firstDay === "" && lastDay === "") return null;
  if (lastDay === "") return `${dayLabel(firstDay)} or later`;
  if (firstDay === "") return `${dayLabel(lastDay)} or earlier`;
  if (firstDay === lastDay) return dayLabel(firstDay);
  return `${dayLabel(firstDay)} – ${dayLabel(lastDay)}`;
}
