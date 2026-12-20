// Text from outside, such as a file name, a folder name, or a server's reply,
// is untrusted. It is only ever rendered as text, never as markup, a path, or
// a download name. Control and bidi characters become visible codes, so the
// text can't reorder or hide what is around it.

export type TextPart =
  | { kind: "text"; text: string }
  /** A neutralized character, written as its code point, such as U+202E. */
  | { kind: "code"; text: string };

export interface DisplayText {
  /** The whole text with codes in place, for labels. */
  text: string;
  /** Shortened from its end when space runs out. */
  start: TextPart[];
  /** Always shown, so a file name's extension stays visible. Empty for short text. */
  end: TextPart[];
}

export interface FittedText {
  /** Start had no room for a character and "…", so only the ending shows. */
  startHidden: boolean;
  shownStart: TextPart[];
  hiddenStart: TextPart[];
  shownEnd: TextPart[];
  hiddenEnd: TextPart[];
  /** Uncut width in px, kept on a sizer so flex layouts remember the demand. */
  naturalWidth: number;
}

export interface TextMeasure {
  /** Width in px of a horizontal ellipsis in the element's font. */
  ellipsis(): number;
  /** Width in px of parts rendered on one line without wrapping. */
  width(parts: TextPart[]): number;
}

/** Tolerance in px so subpixel measurement noise doesn't cut text that fits. */
const FIT_EPSILON = 0.05;

/** Character clusters kept at the end of long text. */
const ENDING = 12;
/** The most clusters the ending grows to, so a cut can avoid reordering. */
const LONGEST_ENDING = 24;

// C0 and C1 controls and DEL, Unicode's Bidi_Control set, and the line and
// paragraph separators, which break a line like a control would.
const NEUTRALIZED = /[\p{Cc}\p{Bidi_Control}\u2028\u2029]/u;

// The scripts written right to left, which Unicode gives bidi class R or AL.
const RIGHT_TO_LEFT =
  /[\p{Script=Hebrew}\p{Script=Arabic}\p{Script=Syriac}\p{Script=Thaana}\p{Script=Nko}\p{Script=Samaritan}\p{Script=Mandaic}\p{Script=Adlam}]/u;

const clusters = new Intl.Segmenter("en", { granularity: "grapheme" });

export type DisplayName =
  | { kind: "missing"; text: "(no file name)" }
  | ({ kind: "name" } & DisplayText);

/** Formats an untrusted file name, showing "(no file name)" when absent or empty. */
export function displayName(name: string | null): DisplayName {
  // An empty name, which only a direct request can store, has nothing to show.
  if (name === null || name === "") {
    return { kind: "missing", text: "(no file name)" };
  }
  return { kind: "name", ...displayText(name) };
}

export function displayText(value: string): DisplayText {
  // Cut between clusters, so no symbol is split across the two halves.
  const segments = segment(value);
  const cut =
    segments.length > ENDING
      ? orderedCut(segments, segments.length - ENDING)
      : segments.length;
  const start = toParts(segments.slice(0, cut));
  const end = toParts(segments.slice(cut));
  const text = [...start, ...end].map((part) => part.text).join("");
  return { text, start, end };
}

/**
 * Text in two parts that are never cut apart from each other: the start loses
 * its end when space runs out, and the end always shows. With no end, the
 * text is cut at its end.
 */
export function displayParts(start: string, end = ""): DisplayText {
  const startParts = toParts(segment(start));
  const endParts = toParts(segment(end));
  const text = [...startParts, ...endParts].map((part) => part.text).join("");
  return { text, start: startParts, end: endParts };
}

interface TextUnit {
  part: TextPart;
  isSpace: boolean;
}

/**
 * Splits display into visible and hidden parts that fit within available px,
 * or returns null when the whole text fits without cutting.
 *
 * Cuts fall only between grapheme clusters and whole code badges, never inside
 * one, and drop spaces adjacent to the "…". A split start with no room for at
 * least one unit and "…" beside the ending gives way completely, and a long
 * ending then loses its front behind "…".
 */
export function fitDisplayText(
  display: DisplayText,
  available: number,
  measure: TextMeasure,
): FittedText | null {
  if (available <= 0) return null;
  const fullStart = display.start.length > 0 ? measure.width(display.start) : 0;
  const fullEnd = display.end.length > 0 ? measure.width(display.end) : 0;
  const naturalWidth = fullStart + fullEnd;
  if (naturalWidth <= available + FIT_EPSILON) return null;

  const ellipsisWidth = measure.ellipsis();

  if (display.end.length > 0) {
    // Keep the ending whole while at least one start unit and "…" fit beside it.
    if (display.start.length > 0 && available - fullEnd >= ellipsisWidth) {
      const units = splitUnits(display.start);
      const budget = available - fullEnd - ellipsisWidth;
      let count = maxPrefix(units, budget, measure);
      while (count > 0 && units[count - 1].isSpace) count--;
      if (count > 0) {
        return {
          startHidden: false,
          shownStart: joinUnits(units.slice(0, count)),
          hiddenStart: joinUnits(units.slice(count)),
          shownEnd: display.end,
          hiddenEnd: [],
          naturalWidth,
        };
      }
    }

    // No room for a cut start beside the ending: drop the start altogether.
    if (fullEnd <= available + FIT_EPSILON) {
      return {
        startHidden: true,
        shownStart: [],
        hiddenStart: display.start,
        shownEnd: display.end,
        hiddenEnd: [],
        naturalWidth,
      };
    }

    const endUnits = splitUnits(display.end);
    const budget = available - ellipsisWidth;
    let suffix = maxSuffix(endUnits, budget, measure);
    while (suffix > 0 && endUnits[endUnits.length - suffix].isSpace) suffix--;
    const cut = endUnits.length - suffix;
    return {
      startHidden: true,
      shownStart: [],
      hiddenStart: display.start,
      shownEnd: joinUnits(endUnits.slice(cut)),
      hiddenEnd: joinUnits(endUnits.slice(0, cut)),
      naturalWidth,
    };
  }

  const units = splitUnits(display.start);
  const budget = available - ellipsisWidth;
  let count = maxPrefix(units, budget, measure);
  while (count > 0 && units[count - 1].isSpace) count--;
  return {
    startHidden: false,
    shownStart: joinUnits(units.slice(0, count)),
    hiddenStart: joinUnits(units.slice(count)),
    shownEnd: [],
    hiddenEnd: [],
    naturalWidth,
  };
}

function splitUnits(parts: TextPart[]): TextUnit[] {
  const units: TextUnit[] = [];
  for (const part of parts) {
    if (part.kind === "code") {
      units.push({ part, isSpace: false });
      continue;
    }
    for (const cluster of segment(part.text)) {
      units.push({
        part: { kind: "text", text: cluster },
        isSpace: /^\s+$/u.test(cluster),
      });
    }
  }
  return units;
}

function joinUnits(units: TextUnit[]): TextPart[] {
  const parts: TextPart[] = [];
  for (const { part } of units) {
    const last = parts.at(-1);
    if (part.kind === "text" && last?.kind === "text") {
      parts[parts.length - 1] = { kind: "text", text: last.text + part.text };
    } else {
      parts.push(part);
    }
  }
  return parts;
}

function maxPrefix(
  units: TextUnit[],
  budget: number,
  measure: TextMeasure,
): number {
  if (budget <= 0 || units.length === 0) return 0;
  let lo = 0;
  let hi = units.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (measure.width(joinUnits(units.slice(0, mid))) <= budget + FIT_EPSILON) {
      lo = mid;
    } else {
      hi = mid - 1;
    }
  }
  return lo;
}

function maxSuffix(
  units: TextUnit[],
  budget: number,
  measure: TextMeasure,
): number {
  if (budget <= 0 || units.length === 0) return 0;
  let lo = 0;
  let hi = units.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (
      measure.width(joinUnits(units.slice(units.length - mid))) <=
      budget + FIT_EPSILON
    ) {
      lo = mid;
    } else {
      hi = mid - 1;
    }
  }
  return lo;
}

function segment(value: string): string[] {
  return Array.from(clusters.segment(value), ({ segment }) => segment);
}

function toParts(segments: string[]): TextPart[] {
  const parts: TextPart[] = [];
  let text = "";
  for (const segment of segments) {
    // A cluster can hold more than one control, such as CR LF.
    for (const character of segment) {
      if (!NEUTRALIZED.test(character)) {
        text += character;
        continue;
      }
      if (text !== "") parts.push({ kind: "text", text });
      text = "";
      parts.push({ kind: "code", text: codePoint(character) });
    }
  }
  if (text !== "") parts.push({ kind: "text", text });
  return parts;
}

function codePoint(character: string): string {
  // A neutralized character is never empty.
  const value = character.codePointAt(0) as number;
  return `U+${value.toString(16).toUpperCase().padStart(4, "0")}`;
}

type Kind = "ltr" | "rtl" | "number" | "neutral";
type Flow = "ltr" | "rtl" | "neutral";

/**
 * Moves the cut out of any run that reads against the text's direction.
 *
 * The two halves are laid out apart, each in the text's direction, so a cut
 * inside such a run draws the run's halves in swapped order. The ending of
 * "חשבונית לחודש נובמבר 2026 - סופי.eml" started inside "2026", and the row
 * read "6202" with room for the whole name. The nearest cut outside a run
 * wins, and the longer ending wins a tie. Text with no such cut keeps the
 * first one.
 */
function orderedCut(segments: string[], cut: number): number {
  const kinds = segments.map(kind);
  // The direction <bdi> takes: its first letter's, or left to right.
  const base = kinds.find((each) => each === "ltr" || each === "rtl") ?? "ltr";
  const flows = runFlows(kinds, base);
  for (let distance = 0; distance < segments.length; distance++) {
    for (const candidate of [cut - distance, cut + distance]) {
      const ending = segments.length - candidate;
      if (candidate < 1 || ending < 1 || ending > LONGEST_ENDING) continue;
      if (keepsOrder(flows, base, candidate)) return candidate;
    }
  }
  return cut;
}

/** A code, such as U+202E, is drawn in Latin letters. */
function kind(segment: string): Kind {
  if (Array.from(segment).some((character) => NEUTRALIZED.test(character))) {
    return "ltr";
  }
  // Before the scripts, because Arabic-Indic digits are in the Arabic script.
  if (/^\p{Nd}/u.test(segment)) return "number";
  if (RIGHT_TO_LEFT.test(segment)) return "rtl";
  if (/^\p{L}/u.test(segment)) return "ltr";
  return "neutral";
}

/**
 * The direction each cluster reads in, as the Unicode bidi rules order it.
 * Digits read left to right in right-to-left text. In left-to-right text,
 * digits after right-to-left letters join their run.
 */
function runFlows(kinds: Kind[], base: "ltr" | "rtl"): Flow[] {
  let strong = base;
  return kinds.map((each) => {
    if (each === "ltr" || each === "rtl") strong = each;
    if (each !== "number") return each;
    return base === "rtl" ? "ltr" : strong;
  });
}

/**
 * A cut keeps the order when the letters on either side of it don't both
 * belong to a run against the text's direction.
 */
function keepsOrder(flows: Flow[], base: Flow, cut: number): boolean {
  const before = flows.slice(0, cut).findLast((flow) => flow !== "neutral");
  const after = flows.slice(cut).find((flow) => flow !== "neutral");
  if (before === undefined || after === undefined) return true;
  return before === base || after === base;
}
