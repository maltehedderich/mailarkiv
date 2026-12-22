import type {
  FailureEvent,
  IntegrityCheck,
  IntegrityCounts,
  IntegrityStopCause,
} from "#lib/api.js";
import { formatCount } from "#lib/format/count.js";

import type { StateWords } from "./search.js";

/** The dependency the status page's load declares, so a reload reruns only it. */
export const STATUS_DATA = "app:status";

/** How long the page waits between reloads while a check runs. */
export const CHECK_REFRESH_MS = 1000;

/** Why a check stopped, and what to do before the next one. */
export const STOP_CAUSE_WORDS: Record<
  IntegrityStopCause,
  { what: string; next: string }
> = {
  permission_denied: {
    what: "MailArkiv isn't allowed to read all of the stored originals.",
    next: "Fix the permissions on the storage location, then check again.",
  },
  storage_unreadable: {
    what: "The folder with the stored originals is missing or isn't a folder.",
    next: "Check that the storage location is mounted, then check again.",
  },
  storage_error: {
    what: "Reading the catalog or the stored originals failed.",
    next: "Check the disk and the server log, then check again.",
  },
};

function counted(count: number, noun: string): string[] {
  if (count === 0) return [];
  return [`${formatCount(count)} ${noun}${count === 1 ? "" : "s"}`];
}

/** What a finished check found, such as "1 missing original", or null. */
export function countSummary(counts: IntegrityCounts): string | null {
  const parts = [
    ...counted(counts.missingOriginal, "missing original"),
    ...counted(counts.damagedOriginal, "damaged original"),
    ...counted(counts.unreferencedOriginal, "unreferenced original"),
  ];
  if (counts.catalogDamaged > 0) {
    parts.push(parts.length === 0 ? "Catalog damaged" : "catalog damaged");
  }
  return parts.length === 0 ? null : parts.join(", ");
}

export function checkWords(check: IntegrityCheck): StateWords {
  switch (check.state) {
    case "not_run":
      return { word: "Not run since the server started", tone: "neutral" };
    case "running":
      return { word: "Checking", tone: "neutral" };
    case "stopped":
      return { word: "Stopped", tone: "bad" };
    case "finished": {
      const { counts } = check;
      const summary = countSummary(counts);
      if (summary === null) return { word: "No problems found", tone: "ok" };
      // An unreferenced original needs nothing done.
      const onlyUnreferenced =
        counts.missingOriginal === 0 &&
        counts.damagedOriginal === 0 &&
        counts.catalogDamaged === 0;
      return { word: summary, tone: onlyUnreferenced ? "warn" : "bad" };
    }
  }
}

export function checkProgress(checked: number, total: number): string {
  return `${formatCount(checked)} of ${formatCount(total)} ${total === 1 ? "original" : "originals"} checked`;
}

/**
 * Changes whenever the check starts, finishes, or stops. A quick check can
 * finish between two reloads, so its state word alone could stay the same.
 */
export function checkKey(check: IntegrityCheck): string {
  return [
    check.state,
    check.state === "not_run" ? null : check.lastFinishedAt,
    check.state === "stopped" ? check.stoppedAt : null,
  ].join(" ");
}

/** The status fields that list and count findings. */
export interface Findings {
  failures: FailureEvent[];
  unreferenced: readonly unknown[];
  unreferencedTotal: number;
  missingOriginalTotal: number;
  damagedOriginalTotal: number;
}

/** Says how many findings Problems leaves out, or null when it lists all. */
export function findingsNote(findings: Findings): string | null {
  const catalog = findings.failures.filter(
    ({ category }) => category === "catalog_damaged",
  ).length;
  const originals = findings.failures.filter(
    ({ category, restored }) =>
      !restored &&
      (category === "stored_original_missing" ||
        category === "stored_original_damaged"),
  ).length;
  const shown = catalog + originals + findings.unreferenced.length;
  const total =
    catalog +
    findings.missingOriginalTotal +
    findings.damagedOriginalTotal +
    findings.unreferencedTotal;
  if (shown >= total) return null;
  return `Showing ${formatCount(shown)} of ${formatCount(total)} findings. The server log lists up to 1,000 from each check.`;
}
