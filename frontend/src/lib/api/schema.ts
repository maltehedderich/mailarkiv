// What the API's schemas share: the server's formats for counts, times, and
// hashes, and the steps that turn its snake_case JSON into the interface's
// camelCase models.

import * as v from "valibot";

/** A whole number from 0, as the server counts, sizes, and numbers things. */
export const count = v.pipe(v.number(), v.safeInteger(), v.minValue(0));

/** A message ID. The catalog numbers messages from 1. */
export const messageId = v.pipe(count, v.minValue(1));

/** An instant the browser can read. The server writes RFC 3339 in UTC. */
export const time = v.pipe(
  v.string(),
  v.check((text) => !Number.isNaN(Date.parse(text))),
);

/** A stored original's SHA-256, in lowercase hex. */
export const contentHash = v.pipe(v.string(), v.regex(/^[0-9a-f]{64}$/));

type Camel<K extends string> = K extends `${infer Head}_${infer Tail}`
  ? `${Head}${Capitalize<Camel<Tail>>}`
  : K;

/** An object's type with its keys renamed as `camel` renames them. */
type CamelKeys<T> = T extends unknown
  ? { [K in keyof T as K extends string ? Camel<K> : K]: T[K] }
  : never;

/**
 * Renames a wire object's snake_case keys to camelCase, such as `list_date`
 * to `listDate`. Values stay as they are: nested objects rename their own.
 */
export function camel<T extends object>(value: T): CamelKeys<T> {
  // CamelKeys spells out the same renaming as a type, which TypeScript can't
  // check against this code.
  return Object.fromEntries(
    Object.entries(value).map(([key, entry]) => [
      key.replace(/_([a-z])/g, (_, letter: string) => letter.toUpperCase()),
      entry,
    ]),
  ) as CamelKeys<T>;
}

/** An error body as a call's result: its code is the result's `kind`. */
export type Refused<T> = T extends { error: infer K }
  ? CamelKeys<{ kind: K } & Omit<T, "error">>
  : never;

/** Turns an error body into the call's result, keeping its other fields. */
export function refused<T extends { error: string }>(body: T): Refused<T> {
  const { error, ...rest } = body;
  // Refused<T> describes this object for each member of a union T, which
  // TypeScript can't follow through the spread.
  return { kind: error, ...camel(rest) } as Refused<T>;
}

/** The query for a list's page, passed as typed, or none when null. */
export function pageQuery(page: string | null): string {
  return page === null ? "" : `?${new URLSearchParams({ page })}`;
}

/** The schema's output, or null when the value doesn't match it. */
export function parseOrNull<T>(
  schema: v.GenericSchema<unknown, T>,
  value: unknown,
): T | null {
  const result = v.safeParse(schema, value);
  return result.success ? result.output : null;
}

/** The value a success body holds, or unavailable when it isn't one. */
export function parseValue<T>(
  schema: v.GenericSchema<unknown, T>,
  body: unknown,
): { kind: "ok"; value: T } | { kind: "unavailable" } {
  const result = v.safeParse(schema, body);
  return result.success
    ? { kind: "ok", value: result.output }
    : { kind: "unavailable" };
}

/**
 * Reads an error body, accepting it only with the HTTP status the contract
 * gives its code. A known code with another status proves nothing.
 */
export function readError<T extends { error: string }>(
  schema: v.GenericSchema<unknown, T>,
  statuses: Readonly<Record<T["error"], number>>,
  status: number,
  body: unknown,
): T | null {
  const error = parseOrNull(schema, body);
  // TypeScript reads `error.error` as string; the schema made it a T["error"].
  return error !== null && statuses[error.error as T["error"]] === status
    ? error
    : null;
}
