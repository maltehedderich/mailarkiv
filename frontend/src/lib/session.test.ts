import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import type { ApiResult, SessionInfo, SignInOffer, SignInState } from "./api";
import {
  clearSignedIn,
  markLedBack,
  markSignedIn,
  markSignedOut,
  planSignIn,
  type ProviderNotice,
  safeNext,
  showsSessionEnded,
  signInPath,
  watchSession,
} from "./session";

// A session that ends while a page is open sends the page to sign-in with a
// message, and signing in returns to the same page. A first visit with no
// session shows no such message.

const ORIGIN = "http://localhost:8080";

/** Browser storage, which Node doesn't provide the way a browser does. */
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

/** Goes on in a new tab, which shares only localStorage with the others. */
const openNewTab = () => vi.stubGlobal("sessionStorage", memoryStorage());

function blockStorage() {
  vi.stubGlobal("sessionStorage", blockedStorage());
  vi.stubGlobal("localStorage", blockedStorage());
}

beforeEach(() => {
  openNewTab();
  vi.stubGlobal("localStorage", memoryStorage());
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

  // Plain sign-in could lead such a tab straight back in through the provider.
  test("after a sign-out in any tab, a tab that was signed in opens the signed-out page", () => {
    markSignedIn();
    markSignedOut();
    expect(signInPath(at("/"))).toBe("/sign-in?show=signed-out");
    expect(signInPath(at("/?page=3#top"))).toBe(
      "/sign-in?show=signed-out&next=%2F%3Fpage%3D3%23top",
    );
  });

  test("a new tab ignores the sign-out", () => {
    markSignedIn();
    markSignedOut();
    openNewTab();
    expect(signInPath(at("/"))).toBe("/sign-in");
    expect(signInPath(at("/status"))).toBe("/sign-in?next=%2Fstatus");
  });

  test("the next session read ends the sign-out for every tab", () => {
    markSignedIn();
    markSignedOut();
    const signedOutTab = sessionStorage;
    openNewTab();
    markSignedIn();
    expect(signInPath(at("/"))).toBe("/sign-in?ended=1");
    vi.stubGlobal("sessionStorage", signedOutTab);
    expect(signInPath(at("/"))).toBe("/sign-in?ended=1");
  });

  test("blocked storage counts as a first visit", () => {
    blockStorage();
    expect(() => markSignedIn()).not.toThrow();
    expect(() => markSignedOut()).not.toThrow();
    expect(() => clearSignedIn()).not.toThrow();
    expect(signInPath(at("/"))).toBe("/sign-in");
  });
});

describe("being led straight back", () => {
  const START = Date.UTC(2026, 11, 31, 12);

  test("twice within ten seconds is a circle, and later it isn't", () => {
    expect(markLedBack(START)).toBe(true);
    expect(markLedBack(START + 9_999)).toBe(false);
    expect(markLedBack(START + 10_000)).toBe(true);
  });

  test("a clock that was set back by hours doesn't make it one", () => {
    expect(markLedBack(START)).toBe(true);
    expect(markLedBack(START - 3_600_000)).toBe(true);
  });

  test("with storage blocked, the first time counts as one", () => {
    blockStorage();
    expect(markLedBack(START)).toBe(false);
  });

  test("the sign-in page that ends a circle doesn't go to the provider", () => {
    markSignedIn();
    expect(signInPath(at("/status"), { stays: true })).toBe(
      "/sign-in?ended=1&show=password&next=%2Fstatus",
    );
    markSignedOut();
    expect(signInPath(at("/status"), { stays: true })).toBe(
      "/sign-in?show=signed-out&next=%2Fstatus",
    );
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
    notice: ProviderNotice | null = null,
  ) => ({ kind: "show", passwords, provider: link, notice });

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

  test.each([
    "/sign-in",
    "/sign-in?ended=1&next=%2Fstatus",
    "/sign-in?show=returned",
  ])("%s leads to setup while there is no account", (path) => {
    for (const needsCode of [true, false]) {
      expect(planSignIn(at(path), { kind: "setup", needsCode })).toEqual({
        kind: "open",
        path: "/setup",
      });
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
  test.each(["refused", "unfinished", "unreachable"] as const)(
    "a sign-in that ended as %s says so beside every way to sign in that is on",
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

  test("a sign-out says so beside every way to sign in that is on", () => {
    const url = at("/sign-in?show=signed-out&next=%2Fstatus");
    for (const passwords of [true, false]) {
      const offer = { passwords, provider };
      expect(planSignIn(url, offers(offer))).toEqual(
        show(passwords, linkTo("/status"), "signed_out"),
      );
      // Another tab has signed in since, so it would no longer be true.
      expect(planSignIn(url, signedIn(offer))).toEqual(
        show(passwords, linkTo("/status")),
      );
    }
  });

  describe("with automatic redirect on", () => {
    const automatic = { ...provider, automatic: true };

    test("a browser without a session goes to the provider", () => {
      for (const passwords of [true, false]) {
        const state = offers({ passwords, provider: automatic });
        expect(planSignIn(at("/sign-in"), state)).toEqual({
          kind: "leave",
          address: linkTo("/").href,
        });
        expect(
          planSignIn(at("/sign-in?ended=1&next=%2F%3Fopen%3D7%23top"), state),
        ).toEqual({ kind: "leave", address: linkTo("/?open=7#top").href });
      }
    });

    test("the provider learns only a page of this site to come back to", () => {
      expect(
        planSignIn(
          at("/sign-in?next=https%3A%2F%2Fevil.test%2F"),
          offers({ passwords: false, provider: automatic }),
        ),
      ).toEqual({ kind: "leave", address: linkTo("/").href });
    });

    // Another tab may have signed in while this one was on its way here.
    test("a browser with a session opens the page the person wanted", () => {
      const state = signedIn({ passwords: false, provider: automatic });
      expect(planSignIn(at("/sign-in?ended=1&next=%2Fstatus"), state)).toEqual({
        kind: "open",
        path: "/status",
      });
      expect(
        planSignIn(at("/sign-in?next=https%3A%2F%2Fevil.test%2F"), state),
      ).toEqual({ kind: "open", path: "/" });
    });

    // Each of these would otherwise send the browser round and round, or sign
    // it in again after a sign-out.
    test.each<[string, ProviderNotice | null]>([
      ["password", null],
      ["", null],
      ["anything", null],
      ["signed-out", "signed_out"],
      ["returned", "not_kept"],
      ["refused", "refused"],
      ["unfinished", "unfinished"],
      ["unreachable", "unreachable"],
    ])("show=%s never leaves the page by itself", (value, notice) => {
      const url = at(`/sign-in?show=${value}&next=%2Fstatus`);
      expect(
        planSignIn(url, offers({ passwords: true, provider: automatic })),
      ).toEqual(show(true, linkTo("/status"), notice));
    });
  });

  describe("behind a proxy that wants a sign-in of its own", () => {
    const redirected: SignInState = { kind: "redirected" };
    const again = (address: string) => ({ kind: "leave", address });
    const url = at("/sign-in?ended=1&next=%2F%3Fopen%3D7%23top");
    const address = "/sign-in?ended=1&next=%2F%3Fopen%3D7%23top";

    test("the page loads itself again once", () => {
      expect(planSignIn(url, redirected)).toEqual(again(address));
      for (let answers = 0; answers < 2; answers++) {
        expect(planSignIn(url, redirected)).toEqual(show(true, null));
      }
    });

    // The browser doesn't load an address that differs only in its fragment.
    test("the address it loads has no fragment", () => {
      expect(planSignIn(at("/sign-in?next=%2Fstatus#top"), redirected)).toEqual(
        again("/sign-in?next=%2Fstatus"),
      );
    });

    test.each([
      ["a session", signedIn(null)],
      ["no session", offers(null)],
      ["an offer", offers({ passwords: false, provider })],
    ])("after %s, it may load itself again another time", (_name, state) => {
      expect(planSignIn(url, redirected)).toEqual(again(address));
      planSignIn(url, state);
      expect(planSignIn(url, redirected)).toEqual(again(address));
      expect(planSignIn(url, redirected)).toEqual(show(true, null));
    });

    test("an answer that isn't usable doesn't count as let through", () => {
      planSignIn(url, redirected);
      expect(planSignIn(url, { kind: "unavailable" })).toEqual(
        show(true, null),
      );
      expect(planSignIn(url, redirected)).toEqual(show(true, null));
    });

    // It couldn't tell a second time from a first, and might never stop.
    test("with storage blocked, the page never loads itself again", () => {
      blockStorage();
      expect(planSignIn(url, redirected)).toEqual(show(true, null));
      expect(planSignIn(at("/sign-in"), offers(null))).toEqual(
        show(true, null),
      );
    });
  });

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
    "/sign-in?show=unreachable",
    "/sign-in?show=signed-out",
  ])("%s shows only the password form without a provider", (path) => {
    const want = show(true, null);
    expect(planSignIn(at(path), offers(null))).toEqual(want);
    expect(
      planSignIn(at(path), offers({ passwords: true, provider: null })),
    ).toEqual(want);
  });

  // The provider can go away while the server runs. With it goes the word that
  // the redirect is on, so an address that led there before has to stay too.
  test.each([
    "/sign-in",
    "/sign-in?next=%2Fstatus",
    "/sign-in?ended=1&next=%2Fstatus",
    "/sign-in?show=password",
    "/sign-in?show=returned",
    "/sign-in?show=unreachable",
    "/sign-in?show=signed-out",
  ])("%s stays and shows no way to sign in when there is none", (path) => {
    const none = { passwords: false, provider: null };
    expect(planSignIn(at(path), offers(none))).toEqual(show(false, null));
  });

  test("a return opens its page even if the provider went away since", () => {
    const want = { kind: "open", path: "/status" };
    const url = at("/sign-in?show=returned&next=%2Fstatus");
    expect(planSignIn(url, signedIn(null))).toEqual(want);
    expect(
      planSignIn(url, signedIn({ passwords: false, provider: null })),
    ).toEqual(want);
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
