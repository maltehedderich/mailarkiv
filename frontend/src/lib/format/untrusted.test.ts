import { describe, expect, test } from "vitest";

import {
  displayParts,
  displayText,
  fitDisplayText,
  type DisplayText,
  type TextMeasure,
  type TextPart,
} from "./untrusted";

// Folder names, source names, and server replies come from outside. They show
// as plain text, control and bidi characters show as codes, and long text
// loses its middle so its ending stays visible. The rule is the one file names
// follow, so file-name.test.ts covers the cut in more detail.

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
