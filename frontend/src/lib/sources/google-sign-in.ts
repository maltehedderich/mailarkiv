// What a sign-in at Google leaves in this tab, whose page goes away meanwhile:
// the mailbox it opened, until its folders are chosen, and the source it was
// started from.

import * as v from "valibot";

import type { OAuthMailbox } from "#lib/api.js";

const MAILBOX_KEY = "mailarkiv:google-mailbox";
const SOURCE_KEY = "mailarkiv:google-source";
/**
 * In localStorage, which all tabs share, from the first mailbox kept until
 * someone may sign in. A tab that wasn't open then finds its mark gone, and
 * drops the mailbox it kept for the last session.
 */
const SESSION_KEY = "mailarkiv:google-session";

/** As long as the server keeps a finished sign-in. */
const KEPT_MS = 15 * 60_000;

const count = v.pipe(v.number(), v.safeInteger(), v.minValue(0));

const MailboxSchema = v.object({
  signInId: v.pipe(v.string(), v.nonEmpty()),
  userName: v.string(),
  folders: v.pipe(
    v.array(
      v.object({
        name: v.string(),
        messages: v.nullable(count),
        allMail: v.optional(v.boolean()),
        trash: v.optional(v.boolean()),
        spam: v.optional(v.boolean()),
      }),
    ),
    // The folder choice tells folders apart by name.
    v.check(
      (folders) =>
        new Set(folders.map(({ name }) => name)).size === folders.length,
    ),
  ),
});

const KeptSchema = v.object({
  until: v.number(),
  session: v.string(),
  mailbox: MailboxSchema,
});

/**
 * Keeps the mailbox that a sign-in opened, so a reload doesn't lose it. The
 * server doesn't give it out twice. It holds the mailbox's address, its folders,
 * and a reference that the server takes only from the session that signed in,
 * and no token, code, or client secret. Returns false if it can't be kept.
 */
export function keepMailbox(mailbox: OAuthMailbox, now = Date.now()): boolean {
  // First, so a full storage can't leave an earlier mailbox in place.
  forgetMailbox();
  try {
    const session = localStorage.getItem(SESSION_KEY) ?? String(now);
    localStorage.setItem(SESSION_KEY, session);
    sessionStorage.setItem(
      MAILBOX_KEY,
      JSON.stringify({ until: now + KEPT_MS, session, mailbox }),
    );
    return true;
  } catch {
    // Storage is blocked or full.
    return false;
  }
}

/**
 * The kept mailbox, or null if there is none, its time is up, someone may have
 * signed in since, or it's broken.
 */
export function keptMailbox(now = Date.now()): OAuthMailbox | null {
  const kept = readKept();
  if (
    kept !== null &&
    now < kept.until &&
    // A clock that was set back would otherwise keep it for longer.
    kept.until <= now + KEPT_MS
  ) {
    return kept.mailbox;
  }
  forgetMailbox();
  return null;
}

/** What this tab kept in the session that is still going on. */
function readKept(): v.InferOutput<typeof KeptSchema> | null {
  try {
    const text = sessionStorage.getItem(MAILBOX_KEY);
    if (text === null) return null;
    const kept = v.safeParse(KeptSchema, JSON.parse(text));
    if (!kept.success) return null;
    const session = localStorage.getItem(SESSION_KEY);
    return kept.output.session === session ? kept.output : null;
  } catch {
    // Storage is blocked, or the text isn't JSON.
    return null;
  }
}

export function forgetMailbox(): void {
  try {
    sessionStorage.removeItem(MAILBOX_KEY);
  } catch {
    // Storage is blocked, so nothing was kept.
  }
}

/**
 * Notes the source that a sign-in is about to connect again, or null for a new
 * mailbox, so the page that Google leads back to can say where to try again.
 * Call it before every sign-in, or the note is about an earlier one.
 */
export function rememberSource(id: number | null): void {
  try {
    if (id === null) sessionStorage.removeItem(SOURCE_KEY);
    else sessionStorage.setItem(SOURCE_KEY, String(id));
  } catch {
    // Storage is blocked. A failed sign-in then leads to a new mailbox.
  }
}

/**
 * Forgets the mailbox in every tab, because the next session may be someone
 * else's. The noted source stays: it names nobody, and a session can end while
 * its owner is at Google.
 */
export function forgetGoogleSignIn(): void {
  forgetMailbox();
  try {
    localStorage.removeItem(SESSION_KEY);
  } catch {
    // Storage is blocked, so no tab kept anything.
  }
}

export function rememberedSource(): number | null {
  let text: string | null;
  try {
    text = sessionStorage.getItem(SOURCE_KEY);
  } catch {
    // Storage is blocked, so nothing was noted.
    return null;
  }
  if (text === null || !/^[1-9]\d*$/.test(text)) return null;
  const id = Number(text);
  return Number.isSafeInteger(id) ? id : null;
}
