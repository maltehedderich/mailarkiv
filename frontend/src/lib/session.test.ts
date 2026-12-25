import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import type { ApiResult, SessionInfo, SignInOffer, SignInState } from "./api";
import {
  clearSignedIn,
  markSignedIn,
  planSignIn,
  type ProviderProblem,
  safeNext,
  showsSessionEnded,
  signInPath,
  watchSession,
} from "./session";

// A session that ends while a page is open sends the page to sign-in with a
// message, and signing in returns to the same page. A first visit with no
// session shows no such message.

const ORIGIN = "http://localhost:8080";

/** sessionStorage, which Node doesn't provide the way a browser tab does. */
function memoryStorage(): Storage {
  const items = new Map<string, string>();
  return {
    get length() {
      return items.size;
    },
    clear: () => items.clear(),
    getItem: (key) => items.get(key) ?? null,
    key: (index) => [...items.keys()][index] ?? null,
    removeItem: (key) => void items.delete(key),
    setItem: (key, value) => void items.set(key, String(value)),
  };
}

/** Storage a browser has blocked, for example in some private windows. */
function blockedStorage(): Storage {
  const refuse = () => {
    throw new DOMException("The operation is insecure.", "SecurityError");
  };
  return {
    length: 0,
    clear: refuse,
    getItem: refuse,
    key: refuse,
    removeItem: refuse,
    setItem: refuse,
  };
}

const at = (path: string) => new URL(path, ORIGIN);

beforeEach(() => {
  vi.stubGlobal("sessionStorage", memoryStorage());
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("signInPath", () => {
  test("a first visit to the list opens plain sign-in", () => {
    expect(signInPath(at("/"))).toBe("/sign-in");
  });

  test("a first visit elsewhere keeps the page to return to", () => {
    expect(signInPath(at("/?page=3"))).toBe("/sign-in?next=%2F%3Fpage%3D3");
  });

  test.each([
    ["/", "/sign-in"],
    ["/status", "/sign-in?next=%2Fstatus"],
    ["/?page=3#top", "/sign-in?next=%2F%3Fpage%3D3%23top"],
  ])(
    "redirects from a load URL at %s without reading its hash",
    (path, want) => {
      const url = at(path);
      // SvelteKit forbids reading load's url.hash in development.
      Object.defineProperty(url, "hash", {
        get() {
          throw new Error("Cannot access event.url.hash");
        },
      });

      expect(signInPath(url)).toBe(want);
    },
  );

  test("an ended session on the list says it ended", () => {
    markSignedIn();
    expect(signInPath(at("/"))).toBe("/sign-in?ended=1");
  });

  test("an ended session keeps the path, query, and fragment", () => {
    markSignedIn();
    expect(signInPath(at("/?page=3#top"))).toBe(
      "/sign-in?ended=1&next=%2F%3Fpage%3D3%23top",
    );
  });

  // The open message and its history are in the query, so sign-in returns
  // to both.
  test("an ended session keeps the open message and its history", () => {
    markSignedIn();
    expect(signInPath(at("/?open=7&message=7"))).toBe(
      "/sign-in?ended=1&next=%2F%3Fopen%3D7%26message%3D7",
    );
  });

  test("after sign-out, the tab counts as a first visit again", () => {
    markSignedIn();
    clearSignedIn();
    expect(signInPath(at("/?page=3"))).toBe("/sign-in?next=%2F%3Fpage%3D3");
  });

  test("blocked storage counts as a first visit", () => {
    vi.stubGlobal("sessionStorage", blockedStorage());
    expect(() => markSignedIn()).not.toThrow();
    expect(() => clearSignedIn()).not.toThrow();
    expect(signInPath(at("/"))).toBe("/sign-in");
  });
});

describe("showsSessionEnded", () => {
  test("shows when the URL says so and this tab was signed in", () => {
    markSignedIn();
    expect(showsSessionEnded(at("/sign-in?ended=1&next=%2F"))).toBe(true);
  });

  // The server's redirect always says ended=1, because it can't know the tab.
  test("hides on a tab that was never signed in", () => {
    expect(showsSessionEnded(at("/sign-in?ended=1&next=%2F"))).toBe(false);
  });

  test("hides after sign-out", () => {
    markSignedIn();
    clearSignedIn();
    expect(showsSessionEnded(at("/sign-in?ended=1"))).toBe(false);
  });

  test.each(["/sign-in", "/sign-in?ended=0", "/sign-in?ended=true"])(
    "hides for %s",
    (path) => {
      markSignedIn();
      expect(showsSessionEnded(at(path))).toBe(false);
    },
  );

  test("hides when storage is blocked", () => {
    vi.stubGlobal("sessionStorage", blockedStorage());
    expect(showsSessionEnded(at("/sign-in?ended=1"))).toBe(false);
  });
});

describe("planSignIn", () => {
  const START = "https://archive.example.test/api/oidc/start";
  const provider = { name: "Example ID", startUrl: START, automatic: false };

  const offers = (offer: SignInOffer | null): SignInState => ({
    kind: "no_session",
    offer,
  });
  const signedIn = (offer: SignInOffer | null): SignInState => ({
    kind: "session",
    offer,
  });

  /** The link to the provider that comes back to `next`. */
  const linkTo = (next: string) => ({
    name: "Example ID",
    href: `${START}?next=${encodeURIComponent(next)}`,
  });
  const show = (
    passwords: boolean,
    link: ReturnType<typeof linkTo> | null,
    problem: ProviderProblem | null = null,
  ) => ({ kind: "show", passwords, provider: link, problem });

  // Every address without news from the provider shows the same ways to sign in,
  // also one whose `show` nobody knows.
  test.each([
    "/sign-in",
    "/sign-in?show=password",
    "/sign-in?show=",
    "/sign-in?show=anything",
    "/sign-in?show=Returned",
    "/sign-in?show=not_kept",
    "/sign-in?ended=1",
  ])("%s shows the ways to sign in that are on", (path) => {
    for (const passwords of [true, false]) {
      const offer = { passwords, provider };
      const want = show(passwords, linkTo("/"));
      expect(planSignIn(at(path), offers(offer))).toEqual(want);
      expect(planSignIn(at(path), signedIn(offer))).toEqual(want);
    }
  });

  test("a return with a session opens the page the person wanted", () => {
    const state = signedIn({ passwords: false, provider });
    expect(planSignIn(at("/sign-in?show=returned"), state)).toEqual({
      kind: "open",
      path: "/",
    });
    expect(
      planSignIn(at("/sign-in?show=returned&next=%2F%3Fopen%3D7%23top"), state),
    ).toEqual({ kind: "open", path: "/?open=7#top" });
  });

  test("a return never opens another site", () => {
    expect(
      planSignIn(
        at("/sign-in?show=returned&next=https%3A%2F%2Fevil.test%2F"),
        signedIn({ passwords: false, provider }),
      ),
    ).toEqual({ kind: "open", path: "/" });
  });

  test("a return without a session says the browser didn't keep it", () => {
    for (const passwords of [true, false]) {
      expect(
        planSignIn(
          at("/sign-in?show=returned&next=%2Fstatus"),
          offers({ passwords, provider }),
        ),
      ).toEqual(show(passwords, linkTo("/status"), "not_kept"));
    }
  });

  // Another tab may have signed in meanwhile. The page still stays, or the
  // person would never learn what happened to this sign-in.
  test.each(["refused", "unfinished"] as const)(
    "a sign-in that was %s says so beside every way to sign in that is on",
    (outcome) => {
      const url = at(`/sign-in?show=${outcome}&next=%2Fstatus`);
      for (const passwords of [true, false]) {
        const offer = { passwords, provider };
        const want = show(passwords, linkTo("/status"), outcome);
        expect(planSignIn(url, offers(offer))).toEqual(want);
        expect(planSignIn(url, signedIn(offer))).toEqual(want);
      }
    },
  );

  test("the link to the provider carries only a page of this site", () => {
    const state = offers({ passwords: true, provider });
    expect(
      planSignIn(at("/sign-in?next=%2F%3Fopen%3D7%26message%3D7%23a"), state),
    ).toEqual(show(true, linkTo("/?open=7&message=7#a")));
    expect(planSignIn(at("/sign-in?next=%2F%2Fevil.test"), state)).toEqual(
      show(true, linkTo("/")),
    );
  });

  // Without a provider the page looks as it did before there was one to
  // connect, whatever its address says.
  test.each([
    "/sign-in",
    "/sign-in?show=password",
    "/sign-in?show=returned",
    "/sign-in?show=refused",
    "/sign-in?show=unfinished",
  ])("%s shows only the password form without a provider", (path) => {
    const want = show(true, null);
    expect(planSignIn(at(path), offers(null))).toEqual(want);
    expect(
      planSignIn(at(path), offers({ passwords: true, provider: null })),
    ).toEqual(want);
  });

  test("a return opens its page even if the provider went away since", () => {
    const want = { kind: "open", path: "/status" };
    const url = at("/sign-in?show=returned&next=%2Fstatus");
    expect(planSignIn(url, signedIn(null))).toEqual(want);
    expect(
      planSignIn(url, signedIn({ passwords: false, provider: null })),
    ).toEqual(want);
  });

  test("passwords stay off the page while they're off and no provider is offered", () => {
    expect(
      planSignIn(at("/sign-in"), offers({ passwords: false, provider: null })),
    ).toEqual(show(false, null));
  });

  // It can't know whether there is a session, so it doesn't say there is none.
  test.each(["/sign-in", "/sign-in?show=password", "/sign-in?show=returned"])(
    "%s shows the password form alone without a usable answer",
    (path) => {
      expect(planSignIn(at(path), { kind: "unavailable" })).toEqual(
        show(true, null),
      );
    },
  );
});

describe("safeNext", () => {
  test.each([
    [null, "/"],
    ["", "/"],
    ["/", "/"],
    ["/?page=3", "/?page=3"],
    ["/?page=3#top", "/?page=3#top"],
    ["/?open=7&message=7", "/?open=7&message=7"],
    [`${ORIGIN}/?page=3`, "/?page=3"],
  ])("accepts %j as %j", (next, want) => {
    expect(safeNext(next, ORIGIN)).toBe(want);
  });

  // Only this origin. Anything else would turn sign-in into an open redirect.
  test.each([
    "//evil.test",
    "//evil.test/?page=3",
    "https://evil.test/",
    "http://localhost:8081/",
    "https://localhost:8080/",
    "http://localhost:8080.evil.test/",
    "/\\evil.test",
    "\\\\evil.test",
    "/\t/evil.test",
    // On this origin as written, but they normalize to //evil.test.
    "/.//evil.test",
    "/..//evil.test",
    `${ORIGIN}//evil.test/`,
    "javascript:alert(1)",
    "data:text/html,<script>alert(1)</script>",
    "http://[::1",
  ])("refuses %j", (next) => {
    expect(safeNext(next, ORIGIN)).toBe("/");
  });
});

describe("watchSession", () => {
  type Read = ApiResult<SessionInfo>;

  let page: EventTarget & { visibilityState: DocumentVisibilityState };
  let windowEvents: EventTarget;

  beforeEach(() => {
    vi.useFakeTimers();
    page = Object.assign(new EventTarget(), {
      visibilityState: "visible" as DocumentVisibilityState,
    });
    windowEvents = new EventTarget();
    vi.stubGlobal("document", page);
    vi.stubGlobal("window", windowEvents);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  /** A session read that answers when the test says so. */
  function heldRead() {
    let answer: (result: Read) => void = () => {};
    const read = vi.fn(
      () => new Promise<Read>((resolve) => (answer = resolve)),
    );
    return { read, answer: (result: Read) => answer(result) };
  }

  const ok = (expiresIn: number): Read => ({
    kind: "ok",
    value: { problemCount: 0, expiresIn },
  });

  const show = () => page.dispatchEvent(new Event("visibilitychange"));
  // Lets an answered read finish its work.
  const settle = () => vi.advanceTimersByTimeAsync(0);

  test("ends the page when the time left runs out, and not before", () => {
    const end = vi.fn();
    watchSession(60, heldRead().read, end);

    vi.advanceTimersByTime(59_999);
    expect(end).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(end).toHaveBeenCalledOnce();
  });

  test("a page shown after the deadline ends at once, without a request", () => {
    const end = vi.fn();
    const { read } = heldRead();
    watchSession(60, read, end);

    // The laptop slept through the deadline, so the timer hasn't fired yet.
    vi.setSystemTime(Date.now() + 61_000);
    show();

    expect(end).toHaveBeenCalledOnce();
    expect(read).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(end).toHaveBeenCalledOnce();
  });

  test("a page shown before the deadline ends if the server says the session ended", async () => {
    const end = vi.fn();
    const { read, answer } = heldRead();
    watchSession(3600, read, end);

    show();
    expect(read).toHaveBeenCalledOnce();
    answer({ kind: "session_ended" });
    await settle();

    expect(end).toHaveBeenCalledOnce();
  });

  test.each(["focus", "pageshow"])("%s reads the session too", async (name) => {
    const end = vi.fn();
    const { read, answer } = heldRead();
    watchSession(3600, read, end);

    windowEvents.dispatchEvent(new Event(name));
    answer({ kind: "session_ended" });
    await settle();

    expect(end).toHaveBeenCalledOnce();
  });

  test("a session still open moves the deadline to the server's time left", async () => {
    const end = vi.fn();
    const { read, answer } = heldRead();
    watchSession(3600, read, end);

    show();
    answer(ok(30));
    await settle();

    await vi.advanceTimersByTimeAsync(29_999);
    expect(end).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(end).toHaveBeenCalledOnce();
  });

  test("a read that fails keeps the page and its deadline", async () => {
    const end = vi.fn();
    const { read, answer } = heldRead();
    watchSession(60, read, end);

    show();
    answer({ kind: "unavailable" });
    await settle();
    expect(end).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(60_000);
    expect(end).toHaveBeenCalledOnce();
  });

  test("a hidden page reads nothing", () => {
    const { read } = heldRead();
    watchSession(3600, read, vi.fn());

    page.visibilityState = "hidden";
    show();

    expect(read).not.toHaveBeenCalled();
  });

  test("events that fire together send one read", () => {
    const { read } = heldRead();
    watchSession(3600, read, vi.fn());

    show();
    windowEvents.dispatchEvent(new Event("focus"));
    windowEvents.dispatchEvent(new Event("pageshow"));

    expect(read).toHaveBeenCalledOnce();
  });

  test("after stop, nothing ends the page", async () => {
    const end = vi.fn();
    const { read, answer } = heldRead();
    const stop = watchSession(60, read, end);

    show();
    stop();
    answer({ kind: "session_ended" });
    await settle();
    show();
    await vi.advanceTimersByTimeAsync(120_000);

    expect(end).not.toHaveBeenCalled();
    expect(read).toHaveBeenCalledOnce();
  });
});
