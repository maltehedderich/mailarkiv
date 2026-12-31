// Where the browser goes when a session ends, what the sign-in page then shows,
// where it returns after sign-in, and how an open page notices that its session
// ended.
//
// The sign-in page says the session ended only if this tab has loaded a
// signed-in page since its last sign-out. A first visit with no session opens
// sign-in without that message. The server's download redirect always sends
// ended=1, because it can't know the tab, so the page checks this tab's flag.
//
// With automatic redirect on, the sign-in page goes to the identity provider
// by itself. A provider that remembers the browser sends it straight back
// signed in, so sign-out has to reach every tab that was open. It leaves a
// mark in localStorage, which all tabs share.

import type { ApiResult, SessionInfo, SignInState } from "#lib/api.js";

/** Set in sessionStorage while this tab has a signed-in page open. */
const SIGNED_IN = "mailarkiv:signed-in";

/** Set in localStorage from a sign-out until a session read succeeds. */
const SIGNED_OUT = "mailarkiv:signed-out";

/** Set in sessionStorage once the sign-in page has loaded itself again. */
const RELOADED = "mailarkiv:sign-in-reloaded";

/** When sign-in last led straight back to this tab's page, in sessionStorage. */
const LED_BACK = "mailarkiv:led-back";

/** Being led back twice within this time is a circle. */
const CIRCLE_MS = 10_000;

/** The signed-in layout calls this after each successful session read. */
export function markSignedIn(): void {
  try {
    sessionStorage.setItem(SIGNED_IN, "1");
    localStorage.removeItem(SIGNED_OUT);
  } catch {
    // Storage is blocked. A later sign-in page then won't say the session
    // ended, which is the only cost.
  }
}

/**
 * Sign-out calls this before it ends the session, if a provider may be on
 * offer. A tab that notices the end at once then finds the mark. The mark may
 * stay after a sign-out that failed: the next session read clears it.
 */
export function markSignedOut(): void {
  try {
    localStorage.setItem(SIGNED_OUT, "1");
  } catch {
    // Storage is blocked. Another open tab may then sign in again through the
    // provider.
  }
}

function wasSignedOut(): boolean {
  try {
    return localStorage.getItem(SIGNED_OUT) === "1";
  } catch {
    return false;
  }
}

/**
 * Sign-out calls this where no provider is on offer, so its sign-in page
 * doesn't say the session ended.
 */
export function clearSignedIn(): void {
  try {
    sessionStorage.removeItem(SIGNED_IN);
  } catch {
    // Storage is blocked, so there is no flag to clear.
  }
}

function wasSignedIn(): boolean {
  try {
    return sessionStorage.getItem(SIGNED_IN) === "1";
  } catch {
    return false;
  }
}

/**
 * Notes that sign-in led straight back to this tab's page. Returns false if it
 * did so a moment ago: the page and the server then disagree about whether the
 * session ended, and would send the tab back and forth.
 */
export function markLedBack(now = Date.now()): boolean {
  try {
    const last = Number(sessionStorage.getItem(LED_BACK));
    if (Math.abs(now - last) < CIRCLE_MS) return false;
    sessionStorage.setItem(LED_BACK, String(now));
    return true;
  } catch {
    // Storage is blocked, so the page couldn't tell a second time from a
    // first, and might never stop.
    return false;
  }
}

/**
 * The sign-in page for a signed-in page whose session read answered a marked
 * 401. A first visit to `/` gets exactly `/sign-in`. After a sign-out in any
 * tab, a tab that had a signed-in page open gets the signed-out page. A new tab
 * doesn't, because someone who opens MailArkiv again wants to sign in. With
 * `stays`, the page waits for a click, whatever the provider remembers.
 */
export function signInPath(
  current: Pick<URL, "href">,
  { stays = false }: { stays?: boolean } = {},
): string {
  const params = new URLSearchParams();
  if (wasSignedIn()) {
    if (wasSignedOut()) params.set("show", "signed-out");
    else params.set("ended", "1");
  }
  if (stays && !params.has("show")) params.set("show", "password");
  // SvelteKit load URLs forbid reading hash. Parse href to preserve the
  // fragment when these client-only pages redirect to sign-in.
  const url = new URL(current.href);
  const next = url.pathname + url.search + url.hash;
  if (next !== "/") params.set("next", next);
  const query = params.toString();
  return query === "" ? "/sign-in" : `/sign-in?${query}`;
}

/**
 * Calls `end` once when the session ends while a signed-in page stays open,
 * so no mail stays on screen after that. Returns a function that stops
 * watching.
 *
 * A timer fires `expiresIn` seconds from now, because a session is never
 * extended. Browsers delay timers in hidden tabs and pause them during sleep,
 * so each time the page is shown it checks again. Past the deadline it ends
 * at once, before any request. Otherwise it reads the session, which catches
 * a sign-out in another tab and a new password.
 */
export function watchSession(
  expiresIn: number,
  readSession: () => Promise<ApiResult<SessionInfo>>,
  end: () => void,
): () => void {
  let deadline = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let reading = false;
  let stopped = false;

  function schedule(seconds: number) {
    clearTimeout(timer);
    deadline = Date.now() + seconds * 1000;
    timer = setTimeout(finish, seconds * 1000);
  }

  function finish() {
    if (stopped) return;
    stop();
    end();
  }

  async function recheck() {
    if (stopped || document.visibilityState !== "visible") return;
    if (Date.now() >= deadline) {
      finish();
      return;
    }
    // Showing a page can fire focus, pageshow, and visibilitychange
    // together, and one read answers for all of them.
    if (reading) return;
    reading = true;
    const session = await readSession();
    reading = false;
    if (stopped) return;
    if (session.kind === "session_ended") finish();
    if (session.kind === "ok") schedule(session.value.expiresIn);
    // When unavailable, the session may still be valid, and the timer still
    // ends the page at the deadline.
  }

  function stop() {
    stopped = true;
    clearTimeout(timer);
    document.removeEventListener("visibilitychange", recheck);
    window.removeEventListener("focus", recheck);
    window.removeEventListener("pageshow", recheck);
  }

  schedule(expiresIn);
  document.addEventListener("visibilitychange", recheck);
  window.addEventListener("focus", recheck);
  window.addEventListener("pageshow", recheck);
  return stop;
}

/** Whether the sign-in page at `url` says the session ended. */
export function showsSessionEnded(url: {
  readonly searchParams: Pick<URLSearchParams, "get">;
}): boolean {
  return url.searchParams.get("ended") === "1" && wasSignedIn();
}

/**
 * How a sign-in at the provider ended without a session here: the browser
 * didn't keep the session, MailArkiv didn't accept the person, the sign-in broke
 * off, or MailArkiv couldn't reach the provider.
 */
export type ProviderProblem =
  "not_kept" | "refused" | "unfinished" | "unreachable";

/** What the sign-in page says about the way here that involved the provider. */
export type ProviderNotice = "signed_out" | ProviderProblem;

/** What the sign-in page does once it knows the session and what is on offer. */
export type SignInPlan =
  /** Opens a page of this app. */
  | { kind: "open"; path: string }
  /** Loads an address in this page's place: the provider's, or its own again. */
  | { kind: "leave"; address: string }
  | {
      kind: "show";
      /** Without passwords and without a provider, nobody can sign in. */
      passwords: boolean;
      /** The provider's name, and the address that starts a sign-in there. */
      provider: { name: string; href: string } | null;
      /** Always null without a provider. */
      notice: ProviderNotice | null;
    };

/**
 * Decides what the sign-in page at `url` does. Every trip to the provider leads
 * back here, and `show` says how it ended. A good one has `show=returned` and
 * doesn't lead to the page the person wanted: a browser that didn't keep the
 * session would find none there and be sent round again.
 *
 * With automatic redirect on, only an address without `show` goes to the
 * provider, so neither a trip that failed nor a sign-out starts another one.
 *
 * It keeps a mark in this tab about the page loading itself again, so call it
 * once for each answer.
 */
export function planSignIn(
  url: {
    readonly origin: string;
    readonly pathname: string;
    readonly search: string;
    readonly searchParams: Pick<URLSearchParams, "get">;
  },
  state: SignInState,
): SignInPlan {
  // Only a whole page can take the proxy's sign-in, which then leads back to
  // this address.
  if (state.kind === "redirected" && markReloaded()) {
    return { kind: "leave", address: url.pathname + url.search };
  }
  // The server still refuses passwords while they're off.
  if (state.kind === "redirected" || state.kind === "unavailable") {
    return { kind: "show", passwords: true, provider: null, notice: null };
  }
  clearReloaded();
  // The archive has no page to return to yet, so `next` is dropped.
  if (state.kind === "setup") return { kind: "open", path: "/setup" };

  const next = safeNext(url.searchParams.get("next"), url.origin);
  const show = url.searchParams.get("show");
  const provider = state.offer?.provider ?? null;
  const automatic = show === null && provider !== null && provider.automatic;
  if (state.kind === "session" && (automatic || show === "returned")) {
    return { kind: "open", path: next };
  }

  if (automatic) {
    return { kind: "leave", address: startAddress(provider.startUrl, next) };
  }
  return {
    kind: "show",
    passwords: state.offer?.passwords ?? true,
    provider: provider && {
      name: provider.name,
      href: startAddress(provider.startUrl, next),
    },
    notice: provider && providerNotice(show, state.kind),
  };
}

/**
 * Notes that the sign-in page loads itself again. Returns false if it did so
 * already and has had no usable answer since.
 */
function markReloaded(): boolean {
  try {
    if (sessionStorage.getItem(RELOADED) === "1") return false;
    sessionStorage.setItem(RELOADED, "1");
    return true;
  } catch {
    // Storage is blocked, so the page couldn't tell a second time from a
    // first, and might never stop.
    return false;
  }
}

function clearReloaded(): void {
  try {
    sessionStorage.removeItem(RELOADED);
  } catch {
    // Storage is blocked, so there is no mark to clear.
  }
}

function providerNotice(
  show: string | null,
  state: "session" | "no_session",
): ProviderNotice | null {
  switch (show) {
    case "signed-out":
      // Another tab may have signed in since.
      return state === "no_session" ? "signed_out" : null;
    case "returned":
      return "not_kept";
    case "refused":
    case "unfinished":
    case "unreachable":
      return show;
    default:
      return null;
  }
}

/** The address that starts a sign-in at the provider and comes back to `next`. */
function startAddress(startUrl: string, next: string): string {
  const address = new URL(startUrl);
  address.searchParams.set("next", next);
  return address.href;
}

/**
 * The page to open after sign-in. `next` comes from the URL, which anyone can
 * write, so only a page on this origin is accepted. Anything else opens the
 * list.
 */
export function safeNext(next: string | null, origin: string): string {
  if (next === null) return "/";
  let url: URL;
  try {
    url = new URL(next, origin);
  } catch {
    return "/";
  }
  // A path that normalizes to //evil.test names another origin once it's
  // resolved again, so the origin check alone isn't enough.
  if (url.origin !== origin || url.pathname.startsWith("//")) return "/";
  return url.pathname + url.search + url.hash;
}
