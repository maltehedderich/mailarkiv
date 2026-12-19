import {
  getMessage,
  getMessageContent,
  getMessageText,
  type ContentResult,
  type Fetch,
  type Message,
  type MessageContent,
  type Observation,
  type Sender,
} from "#lib/api.js";
import { startDownload } from "#lib/download/start.js";
import { entryName } from "#lib/format/entry.js";

// What the message sheet shows for one message, read in one go.

export interface LoadedMessage {
  /** The ID as the address gave it. */
  id: string;
  content: Exclude<ContentResult<MessageContent>, { kind: "session_ended" }>;
  /** The text body, fetched here only when it's the body shown first. */
  text: Promise<ContentResult<string>> | null;
  /** The newest entry, which names a message processing hasn't read. */
  entry: Observation | null;
  /** What the original downloads by, or null when neither read found it. */
  original: { id: number; contentHash: string } | null;
  /** The original's size in bytes, or null when neither read found it. */
  size: number | null;
  /** When MailArkiv first stored it, from the oldest entry, if read. */
  firstArchived: string | null;
}

export type LoadResult =
  { kind: "loaded"; message: LoadedMessage } | { kind: "session_ended" };

/**
 * Reads the message. `signal` stops its requests, and the read then ends as
 * unavailable. The server stops reading for a request that's gone.
 */
export async function loadMessage(
  id: string,
  signal?: AbortSignal,
): Promise<LoadResult> {
  const fetch = signal === undefined ? undefined : stoppedBy(signal);
  const content = await getMessageContent(id, fetch);
  if (content.kind === "session_ended") return content;
  const message = content.kind === "ok" ? content.value : null;
  const text =
    message?.parsed?.html === null && message.parsed.text !== null
      ? getMessageText(message.id, fetch)
      : null;

  // A message processing hasn't read is named by its newest entry, as its row
  // is. When the view can't read the message, the history still gives the
  // hash its original downloads under.
  const capture =
    message === null || message.parsed === null
      ? await getMessage(id, fetch)
      : null;
  if (capture?.kind === "session_ended") return capture;
  const history = capture?.kind === "ok" ? capture.value : null;
  const original = message ?? history;
  return {
    kind: "loaded",
    message: {
      id,
      content,
      text,
      entry: history?.observations[0] ?? null,
      original:
        original === null
          ? null
          : { id: original.id, contentHash: original.contentHash },
      size: original?.size ?? null,
      firstArchived: history?.observations.at(-1)?.observedAt ?? null,
    },
  };
}

/** Fetches that also stop when `signal` aborts, besides their own timeout. */
function stoppedBy(signal: AbortSignal): Fetch {
  return (input, init) =>
    globalThis.fetch(input, {
      ...init,
      signal:
        init?.signal == null ? signal : AbortSignal.any([init.signal, signal]),
    });
}

/** The message's name, as its row shows it: the subject, or its newest entry. */
export function messageName(message: LoadedMessage): string | null {
  const parsed =
    message.content.kind === "ok" ? message.content.value.parsed : null;
  return (
    parsed?.subject ??
    (message.entry === null ? null : entryName(message.entry))
  );
}

/** Downloads the original. The toast names the message as the sheet does. */
export function downloadOriginal(message: LoadedMessage): void {
  if (message.original === null) return;
  void startDownload({ ...message.original, fileName: messageName(message) });
}

/**
 * What names a message before it is deleted, from whatever was read: the
 * parsed message, the list's row, or the capture history when the preview
 * failed. Every text field is untrusted, and each is null when unknown.
 */
export interface Identity {
  /**
   * Processing read the message, so its subject names it, or "(no subject)"
   * as its row says. Otherwise its newest entry names it.
   */
  parsed: boolean;
  /** Null when the message has no subject, or isn't parsed. */
  subject: string | null;
  /** The newest entry, for a message that isn't parsed. */
  entry: Observation | null;
  sender: Sender | null;
  /** RFC 3339 in UTC. */
  date: string | null;
  /** The date is when MailArkiv first stored the message. */
  dateIsArchiveTime: boolean;
  size: number | null;
}

export function identify(
  message: LoadedMessage,
  row: Message | null,
): Identity {
  const content = message.content.kind === "ok" ? message.content.value : null;
  const parsed = content?.parsed ?? null;
  const from = parsed?.from[0];
  // Without the content, only the row knows whether processing read it.
  const summary =
    content === null &&
    (row?.processing === "processed" ||
      row?.processing === "processed_with_problems")
      ? row
      : null;
  const bySubject = parsed !== null || summary !== null;
  const date =
    content !== null
      ? {
          date: content.listDate,
          dateIsArchiveTime: content.dateReason !== null || parsed === null,
        }
      : row !== null
        ? { date: row.listDate, dateIsArchiveTime: row.listDateIsArchiveTime }
        : { date: message.firstArchived, dateIsArchiveTime: true };
  return {
    parsed: bySubject,
    subject: parsed?.subject ?? summary?.subject ?? null,
    entry: bySubject ? null : (message.entry ?? row?.latest ?? null),
    sender:
      from === undefined
        ? (row?.sender ?? null)
        : {
            name: from.name,
            address: from.address,
            more: (parsed?.from.length ?? 1) - 1,
          },
    ...date,
    size: message.size ?? row?.size ?? null,
  };
}
