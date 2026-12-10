import { parseExport, type ExportRecord } from "#lib/api.js";

import type { ExportNote } from "./words.js";

export const EXPORTS_KEY = "mailarkiv:exports";

/** An export this tab started, as the page last heard of it. */
export interface Followed {
  record: ExportRecord;
  note: ExportNote | null;
}

const NOTES: readonly (ExportNote | null)[] = [
  "restarted",
  "unreachable",
  null,
];

/**
 * The exports this tab started, in this tab's sessionStorage, so their
 * toasts survive moving between screens and reloading. Each stays until its
 * toast is dismissed, and all go on sign-out.
 */
export class Exports {
  #storage: () => Storage;
  #all = $state.raw<Followed[]>([]);

  constructor(storage: () => Storage = () => sessionStorage) {
    this.#storage = storage;
    this.#all = this.#read();
  }

  /** Oldest first. */
  get all(): Followed[] {
    return this.#all;
  }

  /** Keeps an export's latest state, in place of the one before. */
  save(record: ExportRecord, note: ExportNote | null = null): void {
    const entry = { record, note };
    const index = this.#all.findIndex((item) => item.record.id === record.id);
    this.#all =
      index === -1 ? [...this.#all, entry] : this.#all.with(index, entry);
    this.#write();
  }

  /** Dismissing an export's toast. */
  drop(id: string): void {
    this.#all = this.#all.filter((item) => item.record.id !== id);
    this.#write();
  }

  /** Sign-out. */
  clear(): void {
    this.#all = [];
    try {
      this.#storage().removeItem(EXPORTS_KEY);
    } catch {
      // Storage is blocked.
    }
  }

  // Stored as MailArkiv's answer, so the same parser checks it.
  #read(): Followed[] {
    try {
      const text = this.#storage().getItem(EXPORTS_KEY);
      if (text === null) return [];
      const stored: unknown = JSON.parse(text);
      if (!Array.isArray(stored)) return [];
      const all: Followed[] = [];
      for (const item of stored) {
        const record = parseExport({ export: item?.record });
        const note: unknown = item?.note;
        if (record === null || !NOTES.some((known) => known === note)) {
          return [];
        }
        all.push({ record, note: note as ExportNote | null });
      }
      return all;
    } catch {
      // Storage is blocked, or the text isn't JSON.
      return [];
    }
  }

  #write(): void {
    try {
      this.#storage().setItem(
        EXPORTS_KEY,
        JSON.stringify(
          this.#all.map(({ record, note }) => ({ record: wire(record), note })),
        ),
      );
    } catch {
      // Storage is blocked or full. The toasts still follow the exports in
      // this page, and a reload loses them.
    }
  }
}

function wire(record: ExportRecord) {
  return {
    id: record.id,
    file_name: record.fileName,
    file_address: record.fileAddress,
    started_at: record.startedAt,
    state: record.state,
    selected: record.selected,
    done: record.done,
    exported: record.exported,
    left_out: record.leftOut,
    bytes_sent: record.bytesSent,
    reason: record.reason,
  };
}

export const exports = new Exports();
