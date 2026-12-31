import type { ImapSource, SmtpSource } from "#lib/api.js";
import { formatCount } from "#lib/format/count.js";
import { displayText } from "#lib/format/untrusted.js";
import { QUIET_WORDS } from "#lib/status/smtp.js";

import { STATE_WORDS } from "./words.js";

// How the sources in the list stand. The list's order, the shape of its rows,
// its counts, and what screen readers hear about a reload all come from it.

type Source = ImapSource | SmtpSource;

export type Standing =
  | "needs_attention"
  | "retrying"
  | "quiet"
  | "problems"
  | "limit_reached"
  | "paused"
  | "undelivered"
  | "steady";

/** The state word of a mail server without a delivery. */
export const NO_DELIVERY_WORD = "No delivery yet";

/** A mailbox and a mail server can have the same ID. */
export function sourceKey(source: Pick<Source, "type" | "id">): string {
  return `${source.type}-${source.id}`;
}

/**
 * Each source's standing. Only a mailbox that goes on after its daily limit
 * keeps its last one while it syncs. The limit can stop it again within the
 * hour, and nothing in the answer says that it had.
 */
export function settle(
  before: ReadonlyMap<string, Standing>,
  sources: readonly Source[],
): Map<string, Standing> {
  return new Map(
    sources.map((source) => {
      const key = sourceKey(source);
      const now = standing(source);
      const goesOn =
        now === "steady" &&
        source.type === "imap" &&
        source.state === "syncing" &&
        before.get(key) === "limit_reached";
      return [key, goesOn ? "limit_reached" : now];
    }),
  );
}

function standing(source: Source): Standing {
  if (source.type === "smtp") {
    if (source.quiet) return "quiet";
    return source.lastDeliveryAt === null ? "undelivered" : "steady";
  }
  switch (source.state) {
    case "syncing":
      return failed(source) ?? withProblems(source) ?? "steady";
    case "waiting":
      return withProblems(source) ?? "steady";
    case "limit_reached":
      return withProblems(source) ?? "limit_reached";
    default:
      return source.state;
  }
}

/**
 * How a mailbox stood before this sync, if its last one failed. It stands so
 * until a sync works, or it would leave the troubled ones at every attempt.
 */
function failed(source: ImapSource): Standing | null {
  switch (source.failure?.category) {
    case undefined:
      return null;
    // Only a person starts the next attempt after these.
    case "sign_in_rejected":
    case "password_unreadable":
      return "needs_attention";
    default:
      return "retrying";
  }
}

function withProblems(source: ImapSource): Standing | null {
  return Object.values(source.problems).some((count) => count > 0)
    ? "problems"
    : null;
}

/** The list's groups, from the top. */
const GROUPS: Record<Standing, number> = {
  needs_attention: 0,
  retrying: 1,
  quiet: 2,
  problems: 2,
  limit_reached: 3,
  paused: 3,
  undelivered: 3,
  steady: 3,
};

/** Whether someone may have to act, so the row says all it knows. */
export function inTrouble(standing: Standing): boolean {
  return GROUPS[standing] < GROUPS.steady;
}

/** A source's place in the list. */
export interface Place {
  key: string;
  /** The group it came in, which stays when its standing changes. */
  group: number;
}

/**
 * The list's order. A source keeps its place while the list is open, whatever
 * happens to it, so no row moves away from under a pointer. One that is new
 * goes to its group, by the server's order there.
 */
export function arrange(
  before: readonly Place[],
  sources: readonly Source[],
  standings: ReadonlyMap<string, Standing>,
): Place[] {
  const ranks = new Map(
    sources.map((source, index) => [sourceKey(source), index]),
  );
  const places = before.filter(({ key }) => ranks.has(key));
  const placed = new Set(places.map(({ key }) => key));
  for (const [key, rank] of ranks) {
    if (placed.has(key)) continue;
    const group = GROUPS[standings.get(key) ?? "steady"];
    const next = places.findIndex(
      (place) =>
        place.group > group ||
        (place.group === group && (ranks.get(place.key) ?? 0) > rank),
    );
    places.splice(next === -1 ? places.length : next, 0, { key, group });
  }
  return places;
}

/** In the order the counts are read out. */
const COUNTED: Record<Standing, (count: number) => string> = {
  needs_attention: (count) =>
    count === 1 ? "needs attention" : "need attention",
  retrying: () => "retrying",
  quiet: () => "quiet",
  problems: () => "with problems",
  limit_reached: () => "at the daily limit",
  paused: () => "paused",
  undelivered: () => "without a delivery yet",
  steady: (count) => (count === 1 ? "other" : "others"),
};

/**
 * How many sources stand in each way, such as "1 retrying, 40 others". With
 * `needing`, it says who needs attention instead of how many.
 */
export function countStandings(
  standings: Iterable<Standing>,
  needing: string | null = null,
): string {
  const counts = new Map<Standing, number>();
  for (const each of standings) counts.set(each, (counts.get(each) ?? 0) + 1);
  if ([...counts.keys()].every((each) => each === "steady")) {
    return "None needs attention or retries";
  }
  return (Object.keys(COUNTED) as Standing[])
    .flatMap((each) => {
      const count = counts.get(each) ?? 0;
      if (count === 0) return [];
      const who =
        each === "needs_attention" && needing !== null
          ? needing
          : formatCount(count);
      return [`${who} ${COUNTED[each](count)}`];
    })
    .join(", ");
}

/**
 * What a screen reader hears after a reload, or null when it brought nothing
 * new. A source that was added or removed isn't a change of standing.
 */
export function describeChanges(
  before: ReadonlyMap<string, Standing>,
  after: ReadonlyMap<string, Standing>,
  sources: readonly Source[],
): string | null {
  const changed = sources.flatMap((source) => {
    const last = before.get(sourceKey(source));
    const now = after.get(sourceKey(source));
    return last === undefined || now === undefined || last === now
      ? []
      : [{ source, now }];
  });
  if (changed.length === 0) return null;
  if (changed.length > 1) {
    const needing = changed.filter(({ now }) => now === "needs_attention");
    const counts = countStandings(
      changed.map(({ now }) => now),
      nameSome(needing.map(({ source }) => displayText(source.name).text)),
    ).replace(/^None/, "none");
    return `${formatCount(changed.length)} sources changed: ${counts}`;
  }
  const [{ source, now }] = changed;
  return `${displayText(source.name).text}: ${newWord(source, now)}`;
}

/** How many sources a sentence names before it counts the rest. */
const NAMES_SAID = 3;

const lists = new Intl.ListFormat("en-US", { type: "conjunction" });

/** Such as "Anna, Ben, Carla, and 2 more", or null without names. */
function nameSome(names: readonly string[]): string | null {
  if (names.length === 0) return null;
  const parts = names.slice(0, NAMES_SAID);
  if (names.length > NAMES_SAID) {
    parts.push(`${formatCount(names.length - NAMES_SAID)} more`);
  }
  return lists.format(parts);
}

function newWord(source: Source, now: Standing): string {
  switch (now) {
    case "quiet":
      return QUIET_WORDS.name;
    case "problems":
      return "Problems";
    case "undelivered":
      return NO_DELIVERY_WORD;
    case "steady":
      return source.type === "imap"
        ? STATE_WORDS[source.state]
        : "a delivery has arrived";
    default:
      return STATE_WORDS[now];
  }
}

/** Whether a source's name, user name, or server has these characters. */
export function matchesFilter(source: Source, filter: string): boolean {
  const wanted = filter.trim().toLowerCase();
  const texts =
    source.type === "imap"
      ? [source.name, source.userName, source.host]
      : [source.name];
  return texts.some((text) => text.toLowerCase().includes(wanted));
}
