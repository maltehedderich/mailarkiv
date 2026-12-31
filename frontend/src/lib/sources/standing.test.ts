import { describe, expect, test } from "vitest";

import type { ImapSource, SmtpSource, SyncFailure } from "#lib/api.js";

import {
  arrange,
  countStandings,
  describeChanges,
  inTrouble,
  matchesFilter,
  settle,
  sourceKey,
  type Place,
  type Standing,
} from "./standing";

const NO_PROBLEMS = {
  unavailableFolders: 0,
  waitingForRetry: 0,
  notArchived: 0,
};

function mailbox(id: number, changes: Partial<ImapSource> = {}): ImapSource {
  return {
    type: "imap",
    id,
    name: `Mailbox ${id}`,
    host: "imap.example.test",
    port: 993,
    security: "tls",
    userName: `user${id}@example.test`,
    signIn: "password",
    state: "waiting",
    journalMailbox: false,
    folders: ["INBOX"],
    progress: null,
    lastSuccess: { at: "2026-11-02T08:15:00Z", archived: 3 },
    collected: 3,
    nextSyncAt: "2026-11-02T08:20:00Z",
    pausedAt: null,
    failure: null,
    problems: NO_PROBLEMS,
    ...changes,
  };
}

function mailServer(id: number, changes: Partial<SmtpSource> = {}): SmtpSource {
  return {
    type: "smtp",
    id,
    name: `Mail server ${id}`,
    networks: ["192.0.2.0/24"],
    journalReports: false,
    createdAt: "2026-11-01T08:15:00Z",
    archived: 3,
    lastDeliveryAt: "2026-11-02T08:15:00Z",
    quiet: false,
    ...changes,
  };
}

type Source = ImapSource | SmtpSource;

/** A mailbox whose last sync failed, waiting for the next or trying again. */
function failing(
  id: number,
  state: "retrying" | "needs_attention" | "syncing" = "retrying",
  category: SyncFailure["category"] = "server_not_reachable",
): ImapSource {
  return mailbox(id, {
    state,
    failure: {
      category,
      since: "2026-11-02T08:15:00Z",
      failedAttempts: 3,
      lastAt: "2026-11-02T09:15:00Z",
      reply: null,
    },
  });
}

const PROBLEMS = { ...NO_PROBLEMS, notArchived: 1 };

const NOTHING: ReadonlyMap<string, Standing> = new Map();

/** The one source's standing after each of these answers in turn. */
function through(...answers: Source[]): Standing[] {
  let settled = NOTHING;
  return answers.map((source) => {
    settled = settle(settled, [source]);
    return settled.get(sourceKey(source))!;
  });
}

/** What is heard after each answer that follows the first. */
function heard(...answers: Source[][]): (string | null)[] {
  let settled = settle(NOTHING, answers[0]);
  return answers.slice(1).map((sources) => {
    const next = settle(settled, sources);
    const words = describeChanges(settled, next, sources);
    settled = next;
    return words;
  });
}

/** The keys in order after each answer in turn. */
function orders(...answers: Source[][]): string[][] {
  let settled = NOTHING;
  let places: Place[] = [];
  return answers.map((sources) => {
    settled = settle(settled, sources);
    places = arrange(places, sources, settled);
    return places.map(({ key }) => key);
  });
}

describe("settle", () => {
  test.each([
    ["waiting", "steady"],
    ["syncing", "steady"],
    ["retrying", "retrying"],
    ["limit_reached", "limit_reached"],
    ["needs_attention", "needs_attention"],
    ["paused", "paused"],
  ] as const)("a mailbox first seen %s is %s", (state, standing) => {
    expect(through(mailbox(1, { state }))).toEqual([standing]);
  });

  test.each(["unavailableFolders", "waitingForRetry", "notArchived"])(
    "%s puts a waiting mailbox among those with problems",
    (count) => {
      const problems = { ...NO_PROBLEMS, [count]: 1 };
      expect(through(mailbox(1, { problems }))).toEqual(["problems"]);
    },
  );

  test.each([
    ["waiting", "problems"],
    ["syncing", "problems"],
    ["limit_reached", "problems"],
    // Someone chose to pause it.
    ["paused", "paused"],
    ["retrying", "retrying"],
    ["needs_attention", "needs_attention"],
  ] as const)("a mailbox with problems that is %s is %s", (state, standing) => {
    expect(through(mailbox(1, { state, problems: PROBLEMS }))).toEqual([
      standing,
    ]);
  });

  test.each([
    ["server_not_reachable", "retrying"],
    ["storage_full", "retrying"],
    ["sign_in_rejected", "needs_attention"],
    ["password_unreadable", "needs_attention"],
  ] as const)(
    "during the attempt after %s a mailbox is %s, also when first seen",
    (category, standing) => {
      const attempt = failing(1, "syncing", category);
      expect(through(attempt)).toEqual([standing]);
      expect(through(mailbox(1), attempt)).toEqual(["steady", standing]);
    },
  );

  test("a failure counts for more than problems during an attempt", () => {
    const attempt = { ...failing(1, "syncing"), problems: PROBLEMS };
    expect(through(attempt)).toEqual(["retrying"]);
  });

  test("a mailbox that goes on after its daily limit isn't steady yet", () => {
    const limited = mailbox(1, { state: "limit_reached" });
    const syncing = mailbox(1, { state: "syncing" });
    expect(
      through(limited, syncing, syncing, limited, syncing, mailbox(1), syncing),
    ).toEqual([
      "limit_reached",
      "limit_reached",
      "limit_reached",
      "limit_reached",
      "limit_reached",
      "steady",
      "steady",
    ]);
    expect(through(limited, failing(1, "syncing"))).toEqual([
      "limit_reached",
      "retrying",
    ]);
  });

  test.each([
    ["delivered", {}, "steady"],
    ["never delivered", { lastDeliveryAt: null }, "undelivered"],
    ["quiet", { quiet: true }, "quiet"],
    [
      "quiet and never delivered",
      { quiet: true, lastDeliveryAt: null },
      "quiet",
    ],
  ] as const)("a mail server that is %s", (_, changes, standing) => {
    expect(through(mailServer(1, changes))).toEqual([standing]);
  });

  test("a mailbox and a mail server with the same ID stand apart", () => {
    const before = settle(NOTHING, [
      mailbox(1, { state: "limit_reached" }),
      mailServer(1),
    ]);
    const after = settle(before, [
      mailbox(1, { state: "syncing" }),
      mailServer(1, { quiet: true }),
    ]);
    expect([...after]).toEqual([
      ["imap-1", "limit_reached"],
      ["smtp-1", "quiet"],
    ]);
  });

  test("a source that is gone is forgotten, so its ID can't bring it back", () => {
    const before = settle(NOTHING, [mailbox(1, { state: "limit_reached" })]);
    const without = settle(before, []);
    expect(without.size).toBe(0);
    expect([...settle(without, [mailbox(1, { state: "syncing" })])]).toEqual([
      ["imap-1", "steady"],
    ]);
  });
});

test.each([
  ["needs_attention", true],
  ["retrying", true],
  ["quiet", true],
  ["problems", true],
  ["limit_reached", false],
  ["paused", false],
  ["undelivered", false],
  ["steady", false],
] as const)("%s is trouble: %s", (standing, expected) => {
  expect(inTrouble(standing)).toBe(expected);
});

describe("arrange", () => {
  test("puts trouble first, and keeps the server's order in each group", () => {
    const [order] = orders([
      mailbox(1),
      mailServer(1, { quiet: true }),
      mailbox(2, { state: "paused" }),
      mailbox(3, { state: "retrying" }),
      mailbox(4, { state: "needs_attention" }),
      mailServer(2, { lastDeliveryAt: null }),
      mailbox(5, { problems: { ...NO_PROBLEMS, notArchived: 1 } }),
      mailbox(6, { state: "needs_attention" }),
      mailbox(7, { state: "limit_reached" }),
    ]);
    expect(order).toEqual([
      "imap-4",
      "imap-6",
      "imap-3",
      "smtp-1",
      "imap-5",
      "imap-1",
      "imap-2",
      "smtp-2",
      "imap-7",
    ]);
  });

  test("nothing moves when a source fails, recovers, or gets a new name", () => {
    const first = [
      mailbox(1),
      mailbox(2, { state: "retrying" }),
      mailbox(3),
      mailServer(1),
    ];
    // The server sorts by name, so mailbox 3 comes first in its answer now.
    const later = [
      mailbox(3, { name: "Anna", state: "needs_attention" }),
      mailbox(1),
      mailbox(2),
      mailServer(1, { quiet: true }),
    ];
    const [before, after] = orders(first, later);
    expect(before).toEqual(["imap-2", "imap-1", "imap-3", "smtp-1"]);
    expect(after).toEqual(before);
  });

  test("a new source takes its place in its group", () => {
    const [, after] = orders(
      [mailbox(1, { state: "needs_attention" }), mailbox(3), mailbox(5)],
      [
        mailbox(1, { state: "needs_attention" }),
        mailbox(2, { state: "needs_attention" }),
        mailbox(3),
        mailbox(4),
        mailbox(5),
        mailbox(6),
        mailServer(3, { quiet: true }),
      ],
    );
    expect(after).toEqual([
      "imap-1",
      "imap-2",
      "smtp-3",
      "imap-3",
      "imap-4",
      "imap-5",
      "imap-6",
    ]);
  });

  test("a new source in trouble doesn't follow one that failed further down", () => {
    const [, after] = orders(
      [mailbox(1, { state: "retrying" }), mailbox(2), mailbox(3)],
      [
        mailbox(1, { state: "retrying" }),
        mailbox(2),
        mailbox(3, { state: "retrying" }),
        mailbox(4, { state: "retrying" }),
      ],
    );
    expect(after).toEqual(["imap-1", "imap-4", "imap-2", "imap-3"]);
  });

  test("a removed source leaves the others in order, and comes back as new", () => {
    const anna = mailbox(1, { state: "retrying" });
    const [, without, back] = orders(
      [anna, mailbox(2), mailServer(1)],
      [mailbox(2), mailServer(1)],
      [mailbox(1), mailbox(2), mailServer(1)],
    );
    expect(without).toEqual(["imap-2", "smtp-1"]);
    expect(back).toEqual(["imap-1", "imap-2", "smtp-1"]);
  });

  test("a mailbox and a mail server with the same ID both have a place", () => {
    const [before, after] = orders(
      [mailbox(1), mailServer(1)],
      [mailbox(1), mailServer(1, { quiet: true })],
    );
    expect(before).toEqual(["imap-1", "smtp-1"]);
    expect(after).toEqual(before);
  });
});

describe("countStandings", () => {
  test("names each standing in order and leaves out those at zero", () => {
    const some = (count: number, standing: Standing) =>
      Array.from({ length: count }, () => standing);
    expect(
      countStandings([
        ...some(32, "steady"),
        "undelivered",
        ...some(2, "paused"),
        "limit_reached",
        "problems",
        "quiet",
        ...some(2, "retrying"),
        "needs_attention",
      ]),
    ).toBe(
      "1 needs attention, 2 retrying, 1 quiet, 1 with problems, 1 at the daily limit, 2 paused, 1 without a delivery yet, 32 others",
    );
    expect(countStandings(["steady", ...some(3, "needs_attention")])).toBe(
      "3 need attention, 1 other",
    );
    expect(countStandings(["paused", "paused"])).toBe("2 paused");
    expect(countStandings(["retrying", ...some(1284, "steady")])).toBe(
      "1 retrying, 1,284 others",
    );
  });

  test("says so when every source is steady", () => {
    expect(countStandings(["steady", "steady"])).toBe(
      "None needs attention or retries",
    );
  });
});

describe("describeChanges", () => {
  test("is silent when nothing changed, also through a sync", () => {
    expect(
      heard(
        [mailbox(1), mailServer(1)],
        [mailbox(1, { state: "syncing" }), mailServer(1)],
        [mailbox(1, { collected: 9 }), mailServer(1, { archived: 9 })],
      ),
    ).toEqual([null, null]);
  });

  test.each([
    ["server_not_reachable", "retrying", "Mailbox 1: Retrying"],
    ["sign_in_rejected", "needs_attention", "Mailbox 1: Needs attention"],
  ] as const)(
    "says %s once, not at every attempt",
    (category, state, failure) => {
      const waiting = failing(1, state, category);
      const attempt = failing(1, "syncing", category);
      expect(
        heard(
          [mailbox(1)],
          [mailbox(1, { state: "syncing" })],
          [waiting],
          [attempt],
          [waiting],
          [waiting],
          [attempt],
          [mailbox(1)],
        ),
      ).toEqual([null, failure, null, null, null, null, "Mailbox 1: Waiting"]);
    },
  );

  test("names the failure when it is first seen during the next attempt", () => {
    expect(heard([mailbox(1)], [failing(1, "syncing")])).toEqual([
      "Mailbox 1: Retrying",
    ]);
  });

  test("a mailbox that someone resumes", () => {
    expect(
      heard(
        [mailbox(1, { state: "paused" })],
        [mailbox(1, { state: "syncing" })],
        [mailbox(1)],
      ),
    ).toEqual(["Mailbox 1: Syncing", null]);
  });

  test.each([
    ["needs_attention", "Mailbox 1: Needs attention"],
    ["limit_reached", "Mailbox 1: Daily limit reached"],
    ["paused", "Mailbox 1: Paused"],
  ] as const)("a mailbox that turns %s", (state, words) => {
    expect(heard([mailbox(1)], [mailbox(1, { state })])).toEqual([words]);
  });

  test("a mailbox that gets problems and loses them", () => {
    const problems = { ...NO_PROBLEMS, unavailableFolders: 1 };
    expect(
      heard([mailbox(1)], [mailbox(1, { problems })], [mailbox(1)]),
    ).toEqual(["Mailbox 1: Problems", "Mailbox 1: Waiting"]);
  });

  test("a mail server that delivers, turns quiet, and delivers again", () => {
    expect(
      heard(
        [mailServer(1, { lastDeliveryAt: null })],
        [mailServer(1)],
        [mailServer(1, { quiet: true })],
        [mailServer(1)],
      ),
    ).toEqual([
      "Mail server 1: a delivery has arrived",
      "Mail server 1: Quiet",
      "Mail server 1: a delivery has arrived",
    ]);
  });

  test("counts several changes that need nobody's attention", () => {
    expect(
      heard(
        [mailbox(1), mailbox(2), mailbox(3, { state: "paused" }), mailbox(4)],
        [
          mailbox(1, { state: "retrying" }),
          mailbox(2, { state: "retrying" }),
          mailbox(3),
          mailbox(4),
        ],
        [mailbox(1), mailbox(2), mailbox(3), mailbox(4)],
      ),
    ).toEqual([
      "3 sources changed: 2 retrying, 1 other",
      "2 sources changed: none needs attention or retries",
    ]);
  });

  test("names those that need attention now, up to three", () => {
    const fail = (id: number) => mailbox(id, { state: "needs_attention" });
    const well = [1, 2, 3, 4, 5].map((id) => mailbox(id));
    const [, two, three, four, five] = well;
    expect(heard(well, [fail(1), fail(2), three, four, five])).toEqual([
      "2 sources changed: Mailbox 1 and Mailbox 2 need attention",
    ]);
    expect(
      heard(well, [fail(1), two, mailbox(3, { state: "paused" }), four, five]),
    ).toEqual(["2 sources changed: Mailbox 1 needs attention, 1 paused"]);
    expect(
      heard(
        well,
        well.map(({ id }) => fail(id)),
      ),
    ).toEqual([
      "5 sources changed: Mailbox 1, Mailbox 2, Mailbox 3, and 2 more need attention",
    ]);
  });

  test("skips a source that is new or gone", () => {
    const paused = mailbox(2, { state: "paused" });
    expect(
      heard(
        [mailbox(1), paused],
        [mailbox(1), paused, mailbox(3, { state: "retrying" })],
        [mailbox(1), mailbox(3, { state: "retrying" })],
      ),
    ).toEqual([null, null]);
  });

  test("names the right one of two sources with the same ID", () => {
    expect(
      heard(
        [mailbox(1), mailServer(1)],
        [mailbox(1), mailServer(1, { quiet: true })],
      ),
    ).toEqual(["Mail server 1: Quiet"]);
  });

  test("a control character in a name is heard as its code", () => {
    const name = "Rechnungen\u202Efdp";
    expect(
      heard([mailbox(1, { name })], [mailbox(1, { name, state: "paused" })]),
    ).toEqual(["RechnungenU+202Efdp: Paused"]);
  });
});

describe("matchesFilter", () => {
  const source = mailbox(1, {
    name: "Büro Köln",
    userName: "Anna@example.test",
    host: "imap.provider.test",
  });

  test.each(["büro", " KÖLN ", "anna@EXAMPLE", "provider.test", "", "  "])(
    "%j finds a mailbox by its name, user name, or server",
    (filter) => {
      expect(matchesFilter(source, filter)).toBe(true);
    },
  );

  test.each(["koeln", "INBOX", "993", "büro  köln"])(
    "%j doesn't find it",
    (filter) => {
      expect(matchesFilter(source, filter)).toBe(false);
    },
  );

  test("a mail server is found by its name only", () => {
    const server = mailServer(1, { name: "Office Postfix" });
    expect(matchesFilter(server, "postfix")).toBe(true);
    expect(matchesFilter(server, "192.0.2")).toBe(false);
  });
});
