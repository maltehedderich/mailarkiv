import { SEARCH_FIELDS, type SearchField, type SearchQuery } from "#lib/api.js";

import { dayRange } from "./dates.js";

/** The search form's fields as typed. Days are `2026-03-29` or empty. */
export interface SearchForm {
  words: string;
  from: string;
  to: string;
  subject: string;
  attachment: string;
  firstDay: string;
  lastDay: string;
  hasAttachments: boolean;
}

/** What a submitted form asks for. */
export type FormReading =
  /** Nothing typed or chosen, so the list shows as Clear leaves it. */
  | { kind: "empty" }
  /** Text with nothing to search for, so the list shows under a line. */
  | { kind: "list" }
  | { kind: "search"; query: SearchQuery }
  /** A mistake the form can name before any request. */
  | { kind: "invalid"; problem: string };

export function emptyForm(): SearchForm {
  return {
    words: "",
    from: "",
    to: "",
    subject: "",
    attachment: "",
    firstDay: "",
    lastDay: "",
    hasAttachments: false,
  };
}

/** Search splits text at everything but letters and digits. */
export function hasTerms(text: string): boolean {
  return /[\p{L}\p{N}]/u.test(text);
}

/** Whether the form looks empty, so there is nothing to clear. */
export function isEmpty(form: SearchForm): boolean {
  const texts = [form.words, form.from, form.to, form.subject, form.attachment];
  return (
    texts.every((text) => text.trim() === "") &&
    form.firstDay === "" &&
    form.lastDay === "" &&
    !form.hasAttachments
  );
}

/** Said when the last day is before the first, before any request. */
export const DAY_ORDER_PROBLEM = "The last day is before the first day.";

/** How many filters the search will use. */
export function filterCount(form: SearchForm): number {
  const texts = [form.from, form.to, form.subject, form.attachment];
  const days = [form.firstDay, form.lastDay];
  return (
    texts.filter(hasTerms).length +
    days.filter((day) => day !== "").length +
    (form.hasAttachments ? 1 : 0)
  );
}

/** Reads the form as a search for page, counting from 1. */
export function readForm(form: SearchForm, page = 1): FormReading {
  if (isEmpty(form)) return { kind: "empty" };
  if (!hasTerms(form.words) && filterCount(form) === 0) return { kind: "list" };
  // Days compare as text in their fixed `yyyy-mm-dd` form.
  if (
    form.firstDay !== "" &&
    form.lastDay !== "" &&
    form.lastDay < form.firstDay
  ) {
    return { kind: "invalid", problem: DAY_ORDER_PROBLEM };
  }
  return {
    kind: "search",
    query: {
      words: form.words.trim(),
      from: form.from.trim(),
      to: form.to.trim(),
      subject: form.subject.trim(),
      attachment: form.attachment.trim(),
      ...dayRange(form.firstDay, form.lastDay),
      hasAttachments: form.hasAttachments,
      page,
    },
  };
}

/** The form field each request field comes from. The page has none. */
const FORM_FIELDS: Record<SearchField, keyof SearchForm | null> = {
  words: "words",
  from: "from",
  to: "to",
  subject: "subject",
  attachment: "attachment",
  list_date_from: "firstDay",
  list_date_before: "lastDay",
  has_attachments: "hasAttachments",
  page: null,
};

/** The form fields behind the request fields search refused, in form order. */
export function refusedFields(fields: SearchField[]): (keyof SearchForm)[] {
  return SEARCH_FIELDS.filter((field) => fields.includes(field))
    .map((field) => FORM_FIELDS[field])
    .filter((name) => name !== null);
}
