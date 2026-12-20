import { describe, expect, test } from "vitest";

import {
  displayName,
  displayParts,
  displayText,
  fitDisplayText,
  type DisplayText,
  type TextMeasure,
  type TextPart,
} from "./untrusted";

// Folder names, file names, source names, and server replies come from
// outside. They show as plain text, control and bidi characters show as codes,
// long text loses its middle so its ending stays visible, and a missing file
// name shows as "(no file name)".

/** The whole text's parts, with neighbouring text joined. */
function parts(display: DisplayText): TextPart[] {
  const joined: TextPart[] = [];
  for (const part of [...display.start, ...display.end]) {
    const last = joined.at(-1);
    if (part.kind === "text" && last?.kind === "text") {
      joined[joined.length - 1] = { kind: "text", text: last.text + part.text };
    } else {
      joined.push(part);
    }
  }
  return joined;
}

function join(list: TextPart[]): string {
  return list.map((part) => part.text).join("");
}

const text = (value: string): TextPart => ({ kind: "text", text: value });
const code = (value: string): TextPart => ({ kind: "code", text: value });

describe("control and bidi characters become codes", () => {
  test.each([
    ["U+202E", "\u202E"],
    ["U+0000", "\u0000"],
    ["U+2028", "\u2028"],
  ])("%s", (shown, character) => {
    const display = displayText(`Ordner${character}Arbeit`);
    expect(parts(display)).toEqual([
      text("Ordner"),
      code(shown),
      text("Arbeit"),
    ]);
    expect(display.text).toBe(`Ordner${shown}Arbeit`);
  });

  test("a server reply keeps no raw control character", () => {
    const display = displayText(
      "NO [AUTHENTICATIONFAILED] Invalid\r\n\u202Ecredentials\u0007",
    );
    expect(display.text).toBe(
      "NO [AUTHENTICATIONFAILED] InvalidU+000DU+000AU+202EcredentialsU+0007",
    );
    for (const part of [...display.start, ...display.end]) {
      expect(part.text).not.toMatch(/[\p{Cc}\p{Bidi_Control}\u2028\u2029]/u);
    }
  });
});

describe("other text stays as it is", () => {
  test.each([
    ["a German folder name", "Entwürfe"],
    [
      "a Hebrew folder name",
      "\u05D3\u05D5\u05D0\u05E8 \u05E0\u05DB\u05E0\u05E1",
    ],
    ["markup", "<b>INBOX</b>"],
    ["a folder path", "Archiv/2026"],
  ])("%s", (_name, value) => {
    const display = displayText(value);
    expect(parts(display)).toEqual([text(value)]);
    expect(display.text).toBe(value);
  });

  test("short text has no separate ending", () => {
    const display = displayText("Entwürfe");
    expect(display.start).toEqual([text("Entwürfe")]);
    expect(display.end).toEqual([]);
  });
});

describe("long text", () => {
  const folder = "Archiv/2026/Projekte/Kunden/Rechnungen/November";

  test("keeps its start and its last 12 characters apart", () => {
    const { start, end } = displayText(folder);
    expect(join(end)).toBe("gen/November");
    expect(join(start)).toBe("Archiv/2026/Projekte/Kunden/Rechnun");
  });

  test("is never cut inside a character cluster", () => {
    const value = `${"a".repeat(30)}\u00E4\u0308${"b".repeat(11)}`;
    const { start, end } = displayText(value);
    expect(join(start) + join(end)).toBe(value);
    expect(join(end)).toBe(`\u00E4\u0308${"b".repeat(11)}`);
  });
});

describe("fitDisplayText", () => {
  // Deterministic widths: 6 px per character, 4 px per space, 40 px per code
  // badge, and 10 px for the ellipsis.
  const measure: TextMeasure = {
    ellipsis: () => 10,
    width: (list) => {
      let total = 0;
      for (const part of list) {
        if (part.kind === "code") {
          total += 40;
          continue;
        }
        for (const ch of part.text) {
          total += ch === " " ? 4 : 6;
        }
      }
      return total;
    },
  };

  test("returns null when the whole text fits, keeping a trailing space in start", () => {
    const file = displayParts("Vertrag zum 1. ", "Dezember.eml");
    const full = measure.width(file.start) + measure.width(file.end);
    expect(fitDisplayText(file, full, measure)).toBeNull();
  });

  test("drops trailing spaces before the ellipsis in a cut name", () => {
    const name = displayParts("Example Newsletter");
    // "Example " (46) + "…" (10) = 56 fits, "Example N" (52) + "…" (10) = 62 doesn't.
    const fitted = fitDisplayText(name, 58, measure);
    expect(fitted).toMatchObject({
      startHidden: false,
      shownStart: [text("Example")],
      hiddenStart: [text(" Newsletter")],
      shownEnd: [],
      hiddenEnd: [],
    });
  });

  test("drops multiple spaces before the ellipsis", () => {
    const name = displayParts("Example   Newsletter");
    // "Example   " (54) + "…" (10) = 64 fits, "Example   N" (60) + "…" = 70 doesn't.
    const fitted = fitDisplayText(name, 66, measure);
    expect(fitted).toMatchObject({
      shownStart: [text("Example")],
      hiddenStart: [text("   Newsletter")],
    });
  });

  test("cuts a long address local part while keeping the domain whole", () => {
    const address = displayParts("noreply_at_shop_example_com", "@icloud.com");
    // "@icloud.com" = 66 px, "…" = 10 px. In 136 px, 60 px remains = 10 chars.
    const fitted = fitDisplayText(address, 136, measure);
    expect(fitted).toEqual({
      startHidden: false,
      shownStart: [text("noreply_at")],
      hiddenStart: [text("_shop_example_com")],
      shownEnd: [text("@icloud.com")],
      hiddenEnd: [],
      naturalWidth: 27 * 6 + 11 * 6,
    });
  });

  test("drops the local part when a character and ellipsis won't fit beside the domain", () => {
    const address = displayParts("news", "@briefing.newsletter.example.com");
    const domainWidth = measure.width(address.end);
    // Exact room for the domain, not enough for "n…".
    const fitted = fitDisplayText(address, domainWidth + 12, measure);
    expect(fitted).toMatchObject({
      startHidden: true,
      shownStart: [],
      hiddenStart: [text("news")],
      shownEnd: [text("@briefing.newsletter.example.com")],
      hiddenEnd: [],
    });
  });

  test("cuts a long domain from its front when it exceeds the available width", () => {
    const address = displayParts("news", "@briefing.newsletter.example.com");
    // 130 px minus 10 px ellipsis = 120 px = 20 chars from the end.
    const fitted = fitDisplayText(address, 130, measure);
    expect(fitted).toMatchObject({
      startHidden: true,
      shownStart: [],
      hiddenStart: [text("news")],
      shownEnd: [text("wsletter.example.com")],
      hiddenEnd: [text("@briefing.ne")],
    });
  });

  test("never cuts inside a code badge or grapheme cluster", () => {
    const name = displayParts("Anna\u202EAdmin");
    // "Anna" (24) + U+202E (40) + "…" (10) = 74. At 60 px only "Anna" fits.
    const fitted = fitDisplayText(name, 60, measure);
    expect(fitted).toMatchObject({
      shownStart: [text("Anna")],
      hiddenStart: [code("U+202E"), text("Admin")],
    });
  });

  test("keeps all units intact across shown and hidden parts", () => {
    const file = displayParts("Vertrag zum 1. ", "Dezember.eml");
    const fitted = fitDisplayText(file, 130, measure);
    expect(fitted).not.toBeNull();
    expect(
      join([
        ...fitted!.shownStart,
        ...fitted!.hiddenStart,
        ...fitted!.shownEnd,
      ]),
    ).toBe("Vertrag zum 1. Dezember.eml");
    expect(join(fitted!.shownStart)).not.toMatch(/\s$/);
  });
});

describe("displayName", () => {
  function named(name: string) {
    const display = displayName(name);
    if (display.kind !== "name") throw new Error(`${name} shows as missing`);
    return display;
  }

  // Unicode's Bidi_Control characters, then C0, DEL, C1, and the line and
  // paragraph separators.
  const NEUTRALIZED = [
    ["U+202E", "\u202E"],
    ["U+202D", "\u202D"],
    ["U+202A", "\u202A"],
    ["U+202B", "\u202B"],
    ["U+202C", "\u202C"],
    ["U+200E", "\u200E"],
    ["U+200F", "\u200F"],
    ["U+061C", "\u061C"],
    ["U+2066", "\u2066"],
    ["U+2067", "\u2067"],
    ["U+2068", "\u2068"],
    ["U+2069", "\u2069"],
    ["U+0000", "\u0000"],
    ["U+0007", "\u0007"],
    ["U+0009", "\t"],
    ["U+000A", "\n"],
    ["U+000D", "\r"],
    ["U+001B", "\u001B"],
    ["U+007F", "\u007F"],
    ["U+0085", "\u0085"],
    ["U+009B", "\u009B"],
    ["U+2028", "\u2028"],
    ["U+2029", "\u2029"],
  ] as const;

  test.each(NEUTRALIZED)("neutralizes %s", (shown, character) => {
    const display = named(`invoice${character}fdp.eml`);
    expect(parts(display)).toEqual([
      text("invoice"),
      code(shown),
      text("fdp.eml"),
    ]);
    expect(display.text).toBe(`invoice${shown}fdp.eml`);
  });

  test("shows both characters of a line break", () => {
    expect(parts(named("a\r\nb.eml"))).toEqual([
      text("a"),
      code("U+000D"),
      code("U+000A"),
      text("b.eml"),
    ]);
  });

  test("a name that is only an override", () => {
    expect(parts(named("\u202E"))).toEqual([code("U+202E")]);
  });

  test("leaves no raw control or bidi character in any part", () => {
    const all = NEUTRALIZED.map(([, character]) => character).join("");
    const display = named(`${"x".repeat(40)}${all}.eml`);
    for (const part of [...display.start, ...display.end]) {
      expect(part.text).not.toMatch(/[\p{Cc}\p{Bidi_Control}\u2028\u2029]/u);
    }
    expect(display.text).not.toMatch(/[\p{Cc}\p{Bidi_Control}\u2028\u2029]/u);
  });

  test.each([
    ["HTML", '<img src=x onerror="alert(1)">.eml'],
    ["a script tag", "<script>alert(1)</script>.eml"],
    ["an entity", "&lt;b&gt;.eml"],
    ["a path", "../../etc/passwd"],
    ["a Windows path", "..\\..\\boot.ini"],
    ["quotes", `"quoted" 'name'.eml`],
    ["right-to-left letters", "חשבונית.eml"],
    ["an emoji sequence", "👩\u200D👩\u200D👧 family.eml"],
  ])("keeps %s intact", (_name, name) => {
    const display = named(name);
    expect(parts(display)).toEqual([text(name)]);
    expect(display.text).toBe(name);
  });

  test("splits a long name keeping 12 clusters and its extension", () => {
    const name = `${"quarterly-statement-".repeat(8)}final.eml`;
    const { start, end } = named(name);
    expect(join(start)).not.toBe("");
    expect(join(end)).toBe("nt-final.eml");
    expect(join(start) + join(end)).toBe(name);
  });

  test("keeps a code in its ending", () => {
    const { end } = named(`${"x".repeat(40)}\u202Elmth.exe`);
    expect(end).toContainEqual(code("U+202E"));
    expect(join(end)).toMatch(/lmth\.exe$/);
  });

  test("is never cut inside an emoji grapheme cluster", () => {
    for (let tail = 0; tail < 24; tail++) {
      const family = "👩\u200D👩\u200D👧";
      const name = `${"a".repeat(30)}${family}${"b".repeat(tail)}.eml`;
      const { start, end } = named(name);
      expect(join(start) + join(end)).toBe(name);
      expect(join(start)).not.toMatch(/\u200D$|\uD83D$/);
      expect(join(end)).not.toMatch(/^\u200D|^[\uDC00-\uDFFF]/);
    }
  });

  test("isn't cut inside a number in a right-to-left name", () => {
    const { end } = named(
      "\u05D7\u05E9\u05D1\u05D5\u05E0\u05D9\u05EA \u05DC\u05D7\u05D5\u05D3\u05E9 \u05E0\u05D5\u05D1\u05DE\u05D1\u05E8 2026 - \u05E1\u05D5\u05E4\u05D9.eml",
    );
    expect(join(end)).toBe(" - \u05E1\u05D5\u05E4\u05D9.eml");
  });

  test("isn't cut inside a Latin word in a right-to-left name", () => {
    const { end } = named(
      "\u05D7\u05E9\u05D1\u05D5\u05E0\u05D9\u05EA \u05DC\u05D7\u05D5\u05D3\u05E9 \u05E0\u05D5\u05D1\u05DE\u05D1\u05E8 final-report.eml",
    );
    expect(join(end)).toBe("final-report.eml");
  });

  test("isn't cut inside right-to-left words in a left-to-right name", () => {
    const { end } = named(
      "Rechnung \u05D7\u05E9\u05D1\u05D5\u05E0\u05D9\u05EA \u05DC\u05D7\u05D5\u05D3\u05E9 \u05E0\u05D5\u05D1\u05DE\u05D1\u05E8.eml",
    );
    expect(join(end)).toBe(".eml");
  });

  test("isn't cut between right-to-left words and the digits after them", () => {
    const { start, end } = named(
      "Scan 2 \u05E4\u05D1\u05E8\u05D5\u05D0\u05E8 2026 final.eml",
    );
    expect(join(end)).toBe(" final.eml");
    expect(join(start)).toBe(
      "Scan 2 \u05E4\u05D1\u05E8\u05D5\u05D0\u05E8 2026",
    );
  });

  test("keeps the first cut when no cut keeps the order", () => {
    const hebrew = "\u05D0".repeat(40);
    const { end } = named(`report ${hebrew}`);
    expect(join(end)).toBe("\u05D0".repeat(12));
  });

  test("shows null and empty names as (no file name)", () => {
    expect(displayName(null)).toEqual({
      kind: "missing",
      text: "(no file name)",
    });
    expect(displayName("")).toEqual({
      kind: "missing",
      text: "(no file name)",
    });
  });
});
