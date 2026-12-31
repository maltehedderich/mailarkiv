import type {
  ImapSource,
  ProblemCounts,
  Security,
  SourceProblemCategory,
  ImapSourceState,
} from "#lib/api.js";
import { formatCount } from "#lib/format/count.js";

/** A state dot's colour role. Neutral uses `--text-4`. */
export type Tone = "ok" | "warn" | "bad" | "neutral";

const STATE_TONES: Record<ImapSourceState, Tone> = {
  waiting: "ok",
  syncing: "neutral",
  retrying: "warn",
  limit_reached: "neutral",
  needs_attention: "bad",
  paused: "neutral",
};

export function stateTone(state: ImapSourceState): Tone {
  return STATE_TONES[state];
}

/**
 * A failed sync collected nothing, so it's bad. An unavailable folder or a
 * message waiting for retry leaves the rest of the source collecting.
 */
export function problemTone(category: SourceProblemCategory): Tone {
  return category === "folder_unavailable" || category === "message_unavailable"
    ? "warn"
    : "bad";
}

export const SECURITY_WORDS: Record<Security, string> = {
  tls: "TLS",
  starttls: "STARTTLS",
};

/** Names each count above zero, or returns null when there are none. */
export function problemSummary(problems: ProblemCounts): string | null {
  const parts = [
    counted(problems.unavailableFolders, "folder", "folders", "unavailable"),
    counted(
      problems.waitingForRetry,
      "message",
      "messages",
      "waiting for retry",
    ),
    counted(problems.notArchived, "message", "messages", "not archived"),
  ].filter((part) => part !== null);
  return parts.length === 0 ? null : parts.join(", ");
}

function counted(
  count: number,
  one: string,
  many: string,
  what: string,
): string | null {
  if (count === 0) return null;
  return `${formatCount(count)} ${count === 1 ? one : many} ${what}`;
}

/**
 * How long a page waits between reloads while a source on it syncs. Archive
 * keeps each source's collected count as a counter, so a reload is cheap.
 */
export const REFRESH_MS = 3000;

/** A timer over 24.8 days ends at once, so a wrong clock can't ask for one. */
const LONGEST_DELAY_MS = 24 * 3_600_000;

/**
 * Milliseconds until a mailbox's page has something new to load, or null when
 * only a person changes it. The sync gets a second to start. While the browser
 * clock runs ahead, a due sync makes it REFRESH_MS until the sync starts.
 */
export function reloadDelay(
  source: Pick<ImapSource, "state" | "nextSyncAt">,
  now: number,
): number | null {
  if (source.state === "syncing") return REFRESH_MS;
  if (source.nextSyncAt === null) return null;
  const delay = Date.parse(source.nextSyncAt) - now + 1000;
  return Math.min(Math.max(REFRESH_MS, delay), LONGEST_DELAY_MS);
}

/** The dependency a sources page's load declares, so a reload reruns only it. */
export const SOURCES_DATA = "app:sources";

/**
 * The documentation's page on the key, which the no-key notice links. The
 * address comes from the file name docs/operator/key.md, so renaming that file
 * breaks this link.
 */
export const KEY_GUIDE_URL = "https://docs.mailarkiv.com/key";

/**
 * The documentation's page on IMAP, which the form for a mailbox links. The
 * address comes from the file name docs/operator/imap.md.
 */
export const IMAP_GUIDE_URL = "https://docs.mailarkiv.com/imap";

/**
 * The documentation's page on SMTP intake, which the notice links while intake
 * is off. The address comes from the file name docs/operator/smtp.md.
 */
export const INTAKE_GUIDE_URL = "https://docs.mailarkiv.com/smtp";

/**
 * The documentation's page on Google mailboxes, which the form for the OAuth
 * client links. The address comes from the file name
 * docs/operator/google-mailboxes.md.
 */
export const GOOGLE_GUIDE_URL = "https://docs.mailarkiv.com/google-mailboxes";

/**
 * The documentation's page on Microsoft 365, which the steps on a source's
 * page link. The address comes from the file name
 * docs/operator/smtp-microsoft-365.md.
 */
export const MICROSOFT_365_GUIDE_URL =
  "https://docs.mailarkiv.com/smtp-microsoft-365";
