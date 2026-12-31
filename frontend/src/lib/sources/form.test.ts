import { describe, expect, test } from "vitest";

import {
  type ServerFolder,
  SYNC_CATEGORIES,
  type SyncCategory,
  type SyncFailure,
} from "#lib/api.js";

import {
  chosenNames,
  currentChoice,
  firstChoice,
  imapFieldProblem,
  isValidName,
  journalMailboxChange,
  leftOut,
  listsFoldersOnOpen,
  mailServerChange,
  needsNewPassword,
  networksProblem,
  parsePort,
  portAfterSwitch,
  splitNetworks,
  trimSourceField,
  widenChoice,
  widenedNetworks,
} from "./form";

// The port defaults to 993 for TLS and 143 for STARTTLS, and every folder
// except Trash, Spam, and shared ones is preselected.

describe("portAfterSwitch", () => {
  test.each([
    ["993", "tls", "starttls", "143"],
    ["143", "starttls", "tls", "993"],
    ["", "tls", "starttls", "143"],
    [" ", "starttls", "tls", "993"],
  ] as const)(
    "%j follows a switch from %s to %s, to %j",
    (port, from, to, want) => {
      expect(portAfterSwitch(port, from, to)).toBe(want);
    },
  );

  test.each([
    ["1993", "tls", "starttls"],
    ["41923", "starttls", "tls"],
    // The other mode's default, typed while this mode was chosen.
    ["993", "starttls", "tls"],
    ["143", "tls", "starttls"],
  ] as const)("a typed %j stays when %s switches to %s", (port, from, to) => {
    expect(portAfterSwitch(port, from, to)).toBe(port);
  });
});

describe("parsePort", () => {
  test.each([
    ["993", 993],
    [" 143 ", 143],
    ["\u200B\u0085 993\uFEFF", 993],
    ["65535", 65535],
    ["0", 0],
  ])("reads %j as %d", (text, want) => {
    expect(parsePort(text)).toBe(want);
  });

  // The server refuses null with invalid_fields naming the port.
  test.each(["", "abc", "99.5", "+5", "1e3", "-1", "99999999999999999999"])(
    "reads %j as null",
    (text) => {
      expect(parsePort(text)).toBeNull();
    },
  );
});

describe("trimSourceField", () => {
  test.each([
    [
      " \t\u0085\u00a0\u200B\uFEFFanna@example.test\uFEFF\u200B\n ",
      "anna@example.test",
    ],
    [" \u200B\uFEFF ", ""],
    [" Anna Office ", "Anna Office"],
    ["a\u200Bb\u200Dc", "a\u200Bb\u200Dc"],
  ])("normalizes %j to %j", (input, expected) => {
    expect(trimSourceField(input)).toBe(expected);
  });
});

describe("firstChoice", () => {
  test("keeps the server's order and checks all but Trash and Spam", () => {
    expect(
      firstChoice([
        { name: "INBOX", messages: 1204 },
        { name: "Gesendete Objekte", messages: 311 },
        { name: "Papierkorb", messages: 40, trash: true },
        { name: "Papierkorb/2024", messages: 7, trash: true },
        { name: "Spamverdacht", messages: 12, spam: true },
        { name: "Archiv/2025", messages: null },
      ]),
    ).toEqual([
      { name: "INBOX", messages: 1204, chosen: true },
      { name: "Gesendete Objekte", messages: 311, chosen: true },
      { name: "Papierkorb", messages: 40, chosen: false },
      { name: "Papierkorb/2024", messages: 7, chosen: false },
      { name: "Spamverdacht", messages: 12, chosen: false },
      { name: "Archiv/2025", messages: null, chosen: true },
    ]);
  });

  test("goes by what the server says, not by a folder's name", () => {
    expect(firstChoice([{ name: "Trash", messages: 2 }])).toEqual([
      { name: "Trash", messages: 2, chosen: true },
    ]);
  });

  test("checks only the folder with all mail, whatever its name", () => {
    expect(
      firstChoice([
        { name: "INBOX", messages: 3 },
        { name: "Rechnungen", messages: 2 },
        { name: "[Gmail]/Alle Nachrichten", messages: 9, allMail: true },
        { name: "[Gmail]/Papierkorb", messages: 1, trash: true },
      ]),
    ).toEqual([
      { name: "INBOX", messages: 3, chosen: false },
      { name: "Rechnungen", messages: 2, chosen: false },
      { name: "[Gmail]/Alle Nachrichten", messages: 9, chosen: true },
      { name: "[Gmail]/Papierkorb", messages: 1, chosen: false },
    ]);
  });

  test("checks nothing when there is only Trash and Spam", () => {
    expect(
      firstChoice([
        { name: "Trash", messages: 2, trash: true },
        { name: "Junk", messages: 1, spam: true },
      ]),
    ).toEqual([
      { name: "Trash", messages: 2, chosen: false },
      { name: "Junk", messages: 1, chosen: false },
    ]);
  });

  const chosen = (folders: ServerFolder[]) => chosenNames(firstChoice(folders));

  test("leaves out folders that others share, whatever they hold", () => {
    expect(
      chosen([
        { name: "INBOX", messages: 3 },
        { name: "Archiv", messages: 3 },
        { name: "Trash", messages: 1, trash: true },
        { name: "shared/ben/INBOX", messages: 8, shared: true },
        { name: "shared/ben/Trash", messages: 8, trash: true, shared: true },
        { name: "Public/Announcements", messages: 2, shared: true },
      ]),
    ).toEqual(["INBOX", "Archiv"]);
  });

  test("checks the mailbox's own folder with all mail beside shared ones", () => {
    expect(
      chosen([
        { name: "INBOX", messages: 3 },
        { name: "shared/ben/All", messages: 9, allMail: true, shared: true },
        { name: "All", messages: 9, allMail: true },
      ]),
    ).toEqual(["All"]);
  });

  test("doesn't take someone else's folder with all mail for the mailbox's own", () => {
    expect(
      chosen([
        { name: "INBOX", messages: 3 },
        { name: "Archiv", messages: 3 },
        { name: "shared/ben/All", messages: 9, allMail: true, shared: true },
      ]),
    ).toEqual(["INBOX", "Archiv"]);
  });
});

describe("leftOut", () => {
  const trash = (name: string) => ({ name, messages: 1, trash: true });
  const spam = (name: string) => ({ name, messages: 1, spam: true });
  const shared = (name: string) => ({ name, messages: 1, shared: true });
  const plain = (name: string) => ({ name, messages: 1 });

  test("is empty where the server says nothing about its folders", () => {
    expect(leftOut([plain("INBOX"), plain("Trash")])).toEqual({
      shared: [],
      trashOrSpam: [],
    });
  });

  test("names a shared folder once, as shared", () => {
    expect(
      leftOut([
        plain("INBOX"),
        trash("Trash"),
        { ...trash("shared/ben/Trash"), shared: true },
        { ...spam("shared/ben/Junk"), shared: true },
      ]),
    ).toEqual({
      shared: ["shared/ben/Trash", "shared/ben/Junk"],
      trashOrSpam: ["Trash"],
    });
  });

  test("leaves out what is below a folder it names, at any depth", () => {
    expect(
      leftOut([
        plain("INBOX"),
        trash("Trash/2024/Mai"),
        trash("Trash"),
        trash("Trash/2024"),
        spam("Junk"),
        shared("shared/ben"),
        shared("shared/ben/Archiv"),
      ]),
    ).toEqual({ shared: ["shared/ben"], trashOrSpam: ["Trash", "Junk"] });
  });

  test("reads the levels of a server that puts dots between them", () => {
    expect(
      leftOut([
        plain("INBOX"),
        trash("INBOX.Trash"),
        trash("INBOX.Trash.2024"),
        spam("INBOX.Junk"),
      ]).trashOrSpam,
    ).toEqual(["INBOX.Trash", "INBOX.Junk"]);
  });

  test("keeps names that only start alike", () => {
    expect(
      leftOut([
        plain("INBOX"),
        spam("Junk"),
        spam("Junk-E-Mail"),
        spam("Junk Email"),
        shared("shared/ben"),
        // The slash is the delimiter here, so this is another person.
        shared("shared/ben.miller"),
      ]),
    ).toEqual({
      shared: ["shared/ben", "shared/ben.miller"],
      trashOrSpam: ["Junk", "Junk-E-Mail", "Junk Email"],
    });
  });
});

describe("listsFoldersOnOpen", () => {
  const failure = (category: SyncCategory): SyncFailure => ({
    category,
    since: "2026-11-14T08:02:10Z",
    failedAttempts: 3,
    lastAt: "2026-11-14T09:47:31Z",
    reply: null,
  });

  test("lists for a source without a failure", () => {
    expect(listsFoldersOnOpen(null)).toBe(true);
  });

  test("lists while a failure is retried, since the next sync signs in anyway", () => {
    for (const category of SYNC_CATEGORIES) {
      if (category === "sign_in_rejected" || category === "password_unreadable")
        continue;
      expect(listsFoldersOnOpen(failure(category))).toBe(true);
    }
  });

  test("doesn't sign in after a rejected sign-in or with an unreadable password", () => {
    expect(listsFoldersOnOpen(failure("sign_in_rejected"))).toBe(false);
    expect(listsFoldersOnOpen(failure("password_unreadable"))).toBe(false);
  });
});

describe("needsNewPassword", () => {
  const since = "2026-11-02T08:14:55Z";
  const source = (category: SyncCategory) => ({
    signIn: "password" as const,
    state: "needs_attention" as const,
    failure: { category, since, failedAttempts: 1, lastAt: since, reply: null },
  });

  test("after a refused password, and after one that can't be read", () => {
    expect(needsNewPassword(source("sign_in_rejected"), true)).toBe(true);
    expect(needsNewPassword(source("password_unreadable"), true)).toBe(true);
  });

  test("not while the server has no key to save one with", () => {
    expect(needsNewPassword(source("password_unreadable"), false)).toBe(false);
  });

  test("not for a Google mailbox, which has none", () => {
    expect(
      needsNewPassword(
        { ...source("sign_in_rejected"), signIn: "google" },
        true,
      ),
    ).toBe(false);
  });

  test("not while another sync tries the saved one again", () => {
    expect(
      needsNewPassword(
        { ...source("sign_in_rejected"), state: "syncing" },
        true,
      ),
    ).toBe(false);
  });

  test("not after a failure that MailArkiv retries, or without one", () => {
    expect(
      needsNewPassword(
        { ...source("server_not_reachable"), state: "retrying" },
        true,
      ),
    ).toBe(false);
    expect(
      needsNewPassword(
        { signIn: "password", state: "waiting", failure: null },
        true,
      ),
    ).toBe(false);
  });
});

describe("currentChoice", () => {
  test("lists a source's folders in sync order, all chosen, with no counts", () => {
    expect(currentChoice(["INBOX", "Projekte"])).toEqual([
      { name: "INBOX", messages: null, chosen: true },
      { name: "Projekte", messages: null, chosen: true },
    ]);
  });
});

describe("widenChoice", () => {
  test("keeps each folder's choice, adds counts, and appends the server's others unchosen", () => {
    const current = [
      { name: "INBOX", messages: null, chosen: true },
      // Gone from the server, so unavailable. It stays until unchecked.
      { name: "Projekte", messages: null, chosen: true },
      // Unchecked in this form before the check.
      { name: "Sent", messages: null, chosen: false },
    ];
    expect(
      widenChoice(current, [
        { name: "INBOX", messages: 3 },
        { name: "Sent", messages: 2 },
        { name: "Drafts", messages: null },
        { name: "Archiv", messages: 1 },
      ]),
    ).toEqual([
      { name: "INBOX", messages: 3, chosen: true },
      { name: "Projekte", messages: null, chosen: true },
      { name: "Sent", messages: 2, chosen: false },
      { name: "Drafts", messages: null, chosen: false },
      { name: "Archiv", messages: 1, chosen: false },
    ]);
  });
});

describe("chosenNames", () => {
  test("lists the chosen folders in the form's order", () => {
    expect(
      chosenNames([
        { name: "INBOX", messages: 3, chosen: true },
        { name: "Sent", messages: 2, chosen: false },
        { name: "Archiv", messages: 1, chosen: true },
      ]),
    ).toEqual(["INBOX", "Archiv"]);
  });
});

describe("journalMailboxChange", () => {
  test.each([
    [false, true, { journalMailbox: true }],
    [true, false, { journalMailbox: false }],
    [false, false, {}],
    [true, true, {}],
  ])("from %j to %j sends %j", (before, now, want) => {
    expect(journalMailboxChange(before, now)).toEqual(want);
  });
});

describe("imapFieldProblem", () => {
  test("asks for a missing user name or password in plain words", () => {
    const nothing = { userName: "", password: "" };
    expect(imapFieldProblem("user_name", nothing)).toBe("Enter the user name.");
    expect(imapFieldProblem("password", nothing)).toBe(
      "Enter the mailbox's password.",
    );
  });

  test.each(["anna\t@example.test", "anna\u0085", "\u0000", "anna\u009F"])(
    "names the hidden character in the user name %j",
    (userName) => {
      expect(imapFieldProblem("user_name", { userName })).toBe(
        "The user name has a hidden character in it, such as a tab. Type it instead of pasting it.",
      );
    },
  );

  test("counts bytes, as the server does, and says so only over the limit", () => {
    const long =
      "Too long. MailArkiv takes at most 1,024 bytes, and this has 1,026.";
    // 513 characters of 2 bytes each.
    expect(imapFieldProblem("password", { password: "ä".repeat(513) })).toBe(
      long,
    );
    expect(imapFieldProblem("user_name", { userName: "a".repeat(1026) })).toBe(
      long,
    );
    expect(imapFieldProblem("password", { password: "ä".repeat(512) })).toBe(
      "Enter the mailbox's password.",
    );
  });

  test("a password may have hidden characters, so they aren't the problem", () => {
    expect(imapFieldProblem("password", { password: "a\tb" })).toBe(
      "Enter the mailbox's password.",
    );
  });

  test("says nothing about the sign-in under another field", () => {
    expect(
      imapFieldProblem("port", { userName: "\t", password: "a".repeat(2000) }),
    ).toBe("Enter a port from 1 to 65535.");
  });
});

describe("mailServerChange", () => {
  const before = {
    name: "Postfix",
    networks: ["192.0.2.1/32", "2001:db8::/64"],
    journalReports: false,
  };

  test.each([
    ["nothing", {}, {}],
    ["the name", { name: "Office" }, { name: "Office" }],
    [
      "a network",
      { networks: ["192.0.2.1/32"] },
      { networks: ["192.0.2.1/32"] },
    ],
    [
      "the networks' order",
      { networks: ["2001:db8::/64", "192.0.2.1/32"] },
      { networks: ["2001:db8::/64", "192.0.2.1/32"] },
    ],
    ["journal reports", { journalReports: true }, { journalReports: true }],
  ])("sends only %s", (_name, change, want) => {
    expect(mailServerChange(before, { ...before, ...change })).toEqual(want);
  });

  test("sends journal reports turned off", () => {
    expect(
      mailServerChange({ ...before, journalReports: true }, before),
    ).toEqual({ journalReports: false });
  });
});

describe("splitNetworks", () => {
  test.each([
    ["", []],
    [" \n\n ", []],
    ["192.0.2.10", ["192.0.2.10"]],
    [
      "192.0.2.10\n 2001:db8::/64 \r\n\n198.51.100.0/24\n",
      ["192.0.2.10", "2001:db8::/64", "198.51.100.0/24"],
    ],
    // As a mail server's own settings list them.
    ["192.0.2.10, 2001:db8::/64", ["192.0.2.10", "2001:db8::/64"]],
    // Left for the server to refuse.
    [
      "mail.example.test\n192.0.2.10/99",
      ["mail.example.test", "192.0.2.10/99"],
    ],
  ])("reads %j as %j", (text, want) => {
    expect(splitNetworks(text)).toEqual(want);
  });
});

// The server has the last word on networks, and its rules are in
// internal/intake/network.go. The entries here are those of its own tests.
describe("networksProblem", () => {
  const GENERAL =
    "Enter 1 to 100 IP addresses or ranges, each only once. A range can't cover every address.";

  test.each([
    ["an IPv4 address", ["192.0.2.10"]],
    ["an IPv6 address", ["2001:db8::1"]],
    ["ranges", ["192.0.2.0/24", "2001:db8::/64"]],
    ["host bits", ["192.0.2.7/24", "2001:db8::7/64"]],
    ["an IPv4 address written as IPv6", ["::ffff:192.0.2.1"]],
    ["an IPv4 range written as IPv6", ["::ffff:192.0.2.0/120"]],
    ["another spelling of an IPv6 address", ["2001:0DB8:0:0::0001"]],
    ["the widest ranges", ["128.0.0.0/1", "8000::/1"]],
    ["the narrowest ranges", ["192.0.2.1/32", "2001:db8::1/128"]],
    ["overlapping ranges", ["192.0.2.0/24", "192.0.2.0/25", "192.0.2.1"]],
    ["pasted padding", [" 192.0.2.1\t", "\u200b192.0.2.2\ufeff"]],
    ["the edges of both kinds", ["0.0.0.0", "255.255.255.255", "::", "::1"]],
  ])("blames no entry that the server accepts: %s", (_name, entries) => {
    expect(networksProblem(entries)).toBe(GENERAL);
  });

  test.each([
    ["a host name", "mail.example.test"],
    ["a port", "192.0.2.1:25"],
    ["brackets", "[2001:db8::1]"],
    ["a closing bracket", "::1]/["],
    ["a range between two addresses", "192.0.2.1-192.0.2.9"],
    ["a prefix length over 32", "192.0.2.0/33"],
    ["a prefix length over 128", "2001:db8::/129"],
    ["a network mask", "192.0.2.0/255.255.255.0"],
    ["no prefix length", "192.0.2.0/"],
    ["a prefix length with a zero in front", "192.0.2.0/024"],
    ["two prefix lengths", "192.0.2.0/24/24"],
    ["a zone", "fe80::1%eth0"],
    ["a zone in a range", "fe80::%eth0/64"],
    ["too few numbers", "192.0.2"],
    ["a number over 255", "192.0.2.256"],
    ["a number with a zero in front", "192.0.2.01"],
    ["too many groups", "1:2:3:4:5:6:7:8:9"],
    ["two gaps", "2001::db8::1"],
    ["a group of five digits", "2001:0db80::1"],
  ])("names %s", (_name, entry) => {
    expect(networksProblem(["192.0.2.1", entry])).toBe(
      `Not an IP address or range: ${entry}.`,
    );
  });

  test("names up to three unreadable entries, each once, and counts the rest", () => {
    expect(networksProblem(["a", "b", "a", "192.0.2.1", "c"])).toBe(
      "Not an IP address or range: a, b, c.",
    );
    expect(networksProblem(["a", "b", "c", "d", "e"])).toBe(
      "Not an IP address or range: a, b, c and 2 more.",
    );
  });

  test("shows a code for what can't be seen in an entry", () => {
    expect(networksProblem(["\u200b"])).toBe(
      "Not an IP address or range: U+200B.",
    );
    expect(networksProblem(["192.0.2\u200b.1", "\u202e1.2.0.291"])).toBe(
      "Not an IP address or range: 192.0.2U+200B.1, U+202E1.2.0.291.",
    );
  });

  test.each([
    ["every IPv4 address", ["0.0.0.0/0"], "0.0.0.0/0"],
    ["host bits", ["192.0.2.1/0"], "192.0.2.1/0"],
    ["every address of both kinds", ["0.0.0.0/0", "::/0"], "0.0.0.0/0, ::/0"],
  ])("names a range with %s", (_name, entries, named) => {
    expect(networksProblem(["192.0.2.1", ...entries])).toBe(
      `Change ${named}. A range can't cover every address.`,
    );
  });

  test("names an entry that is there twice", () => {
    expect(networksProblem(["192.0.2.1", "2001:db8::/64", " 192.0.2.1"])).toBe(
      "Listed twice: 192.0.2.1.",
    );
  });

  test.each([
    ["a range", ["192.0.2.1", "192.0.2.1/32"]],
    ["the same range with host bits", ["192.0.2.0/24", "192.0.2.7/24"]],
    ["IPv6", ["192.0.2.1", "::ffff:192.0.2.1"]],
  ])("leaves a repeat written as %s to the general line", (_name, entries) => {
    expect(networksProblem(entries)).toBe(GENERAL);
  });

  test("leaves every IPv4 address written as IPv6 to the general line", () => {
    expect(networksProblem(["::ffff:0:0/96"])).toBe(GENERAL);
  });

  test("counts more than 100 entries before it looks at them", () => {
    const entries = Array.from({ length: 1200 }, () => "mail.example.test");
    expect(networksProblem(entries)).toBe(
      "Enter at most 100 addresses and ranges. This is 1,200.",
    );
    expect(networksProblem(entries.slice(0, 101))).toBe(
      "Enter at most 100 addresses and ranges. This is 101.",
    );
    expect(networksProblem(entries.slice(0, 100))).toMatch(/^Not an IP/);
  });

  test("has the general line for nothing", () => {
    expect(networksProblem([])).toBe(GENERAL);
  });
});

// What the server saves is in internal/intake/network.go: the range with every
// bit after the prefix length cleared, and IPv4 where IPv6 only wraps it.
describe("widenedNetworks", () => {
  test("names the range that one address in it stands for", () => {
    expect(widenedNetworks(["10.0.0.5/24"])).toEqual({
      lines: ["10.0.0.5/24 is saved as 10.0.0.0/24, a range of 256 addresses."],
      nextStep: "To allow only 10.0.0.5, leave out /24.",
    });
  });

  test.each([
    ["192.0.2.201/25", "192.0.2.128/25", "128"],
    ["192.0.2.1/31", "192.0.2.0/31", "2"],
    ["172.16.77.9/12", "172.16.0.0/12", "1,048,576"],
    ["255.255.255.255/1", "128.0.0.0/1", "2,147,483,648"],
    ["2001:db8::5/64", "2001:db8::/64", "more than 4 billion"],
    ["2001:DB8:0:1::5/56", "2001:db8::/56", "more than 4 billion"],
    ["2001:db8::1ff/120", "2001:db8::100/120", "256"],
    ["2001:db8::1:2:3/96", "2001:db8::1:0:0/96", "4,294,967,296"],
    ["1:2:3:4:5:6:7:8/127", "1:2:3:4:5:6:7:8/127", null],
    ["1:2:3:4:5:6:7:9/127", "1:2:3:4:5:6:7:8/127", "2"],
    ["::ffff:192.0.2.7/120", "192.0.2.0/24", "256"],
  ])("%s is saved as %s, %s addresses", (entry, network, addresses) => {
    expect(widenedNetworks([entry])?.lines ?? null).toEqual(
      addresses === null
        ? null
        : [
            `${entry} is saved as ${network}, a range of ${addresses} addresses.`,
          ],
    );
  });

  test.each([
    ["an address", "10.0.0.5"],
    ["an address with its full length", "10.0.0.5/32"],
    ["an IPv6 address", "2001:db8::5"],
    ["an IPv6 address with its full length", "2001:db8::5/128"],
    ["a range by its first address", "10.0.0.0/24"],
    ["an IPv6 range by its first address", "2001:db8::/64"],
    // The server refuses these, and the line under the field says why.
    ["a range of every address", "10.0.0.5/0"],
    ["every IPv4 address written as IPv6", "::ffff:10.0.0.5/96"],
    ["no address", "mail.example.test/24"],
    ["a prefix length over 32", "10.0.0.5/33"],
  ])("says nothing about %s", (_name, entry) => {
    expect(widenedNetworks([entry])).toBeNull();
  });

  test("finds them among others, and gives several one next step", () => {
    expect(
      widenedNetworks(["192.0.2.0/24", "10.0.0.5/24", "10.0.1.9/30"]),
    ).toEqual({
      lines: [
        "10.0.0.5/24 is saved as 10.0.0.0/24, a range of 256 addresses.",
        "10.0.1.9/30 is saved as 10.0.1.8/30, a range of 4 addresses.",
      ],
      nextStep:
        "To allow only one address, leave out its slash and the number after it.",
    });
  });

  test("names three and counts the rest", () => {
    const entries = [1, 2, 3, 4, 5].map((n) => `10.0.${n}.9/24`);
    expect(widenedNetworks(entries)?.lines.slice(2)).toEqual([
      "10.0.3.9/24 is saved as 10.0.3.0/24, a range of 256 addresses.",
      "2 more entries are saved as a whole range too.",
    ]);
    expect(widenedNetworks(entries.slice(0, 4))?.lines.at(-1)).toBe(
      "1 more entry is saved as a whole range too.",
    );
  });
});

// The data model: a name is 1 to 100 code points after trimming spaces.
describe("isValidName", () => {
  test.each([
    ["Anna"],
    [" Anna "],
    ["a".repeat(100)],
    // 100 code points, 200 UTF-16 units.
    ["😀".repeat(100)],
  ])("accepts %j", (name) => {
    expect(isValidName(name)).toBe(true);
  });

  test.each([[""], ["   "], ["a".repeat(101)], ["😀".repeat(101)]])(
    "refuses %j",
    (name) => {
      expect(isValidName(name)).toBe(false);
    },
  );
});
