import { describe, expect, test } from "vitest";

import { senderDisplay, senderSpoken, senderTitle } from "./sender";

// A sender is untrusted text in two parts. The name may hold "@" and "<", so
// the parts stay apart, and the address keeps its domain in view.

describe("senderDisplay", () => {
  test("a name and an address are separate parts", () => {
    expect(
      senderDisplay({
        name: "Anna Schmidt",
        address: "anna@example.com",
        more: 0,
      }),
    ).toEqual({
      kind: "sender",
      name: {
        text: "Anna Schmidt",
        start: [{ kind: "text", text: "Anna Schmidt" }],
        end: [],
      },
      address: {
        text: "anna@example.com",
        start: [{ kind: "text", text: "anna" }],
        end: [{ kind: "text", text: "@example.com" }],
      },
      more: null,
    });
  });

  // A quoted local part can hold "@", and the domain can't.
  test("the address splits at its last @", () => {
    const shown = senderDisplay({
      name: null,
      address: '"ceo@example.com"@attacker.example',
      more: 0,
    });
    expect(shown.kind === "sender" && shown.address).toMatchObject({
      start: [{ kind: "text", text: '"ceo@example.com"' }],
      end: [{ kind: "text", text: "@attacker.example" }],
    });
  });

  test("an address with no @ shortens at its end", () => {
    const shown = senderDisplay({ name: null, address: "postmaster", more: 0 });
    expect(shown.kind === "sender" && shown.address).toEqual({
      text: "postmaster",
      start: [{ kind: "text", text: "postmaster" }],
      end: [],
    });
  });

  test("no name shows the address once", () => {
    const shown = senderDisplay({
      name: null,
      address: "anna@example.com",
      more: 0,
    });
    expect(shown).toMatchObject({ kind: "sender", name: null });
    expect(shown.kind === "sender" && shown.address?.text).toBe(
      "anna@example.com",
    );
  });

  test("a name equal to the address, ignoring case, shows the address once", () => {
    const shown = senderDisplay({
      name: "Anna@Example.com",
      address: "anna@example.com",
      more: 0,
    });
    expect(shown).toMatchObject({ kind: "sender", name: null });
  });

  // From that isn't a list of addresses keeps its decoded text as the name.
  test("a name without an address shows the name", () => {
    expect(
      senderDisplay({ name: "Undisclosed recipients", address: null, more: 0 }),
    ).toMatchObject({
      kind: "sender",
      name: { text: "Undisclosed recipients" },
      address: null,
    });
  });

  test("control and bidirectional characters become badges", () => {
    const shown = senderDisplay({
      name: "Anna‮evil",
      address: "anna\u0007@exa⁦mple.com",
      more: 0,
    });
    expect(shown).toEqual({
      kind: "sender",
      name: {
        text: "AnnaU+202Eevil",
        start: [
          { kind: "text", text: "Anna" },
          { kind: "code", text: "U+202E" },
          { kind: "text", text: "evil" },
        ],
        end: [],
      },
      address: {
        text: "annaU+0007@exaU+2066mple.com",
        start: [
          { kind: "text", text: "anna" },
          { kind: "code", text: "U+0007" },
        ],
        end: [
          { kind: "text", text: "@exa" },
          { kind: "code", text: "U+2066" },
          { kind: "text", text: "mple.com" },
        ],
      },
      more: null,
    });
  });

  test("further addresses in From show as a count after the first", () => {
    const shown = senderDisplay({
      name: "Anna Schmidt",
      address: "anna@example.com",
      more: 2,
    });
    expect(shown).toMatchObject({
      kind: "sender",
      name: { text: "Anna Schmidt" },
      address: { text: "anna@example.com" },
      more: "and 2 more",
    });
    expect(
      senderDisplay({ name: null, address: "anna@example.com", more: 1 }),
    ).toMatchObject({ more: "and 1 more" });
  });

  // The name looks like an address, so only the parts' styles tell it from
  // the real one, whose domain stays in the part that always shows.
  test("a name that looks like an address stays apart from the address", () => {
    expect(
      senderDisplay({
        name: "ceo@example.com",
        address: "x@attacker.example",
        more: 0,
      }),
    ).toEqual({
      kind: "sender",
      name: {
        text: "ceo@example.com",
        start: [{ kind: "text", text: "ceo@example.com" }],
        end: [],
      },
      address: {
        text: "x@attacker.example",
        start: [{ kind: "text", text: "x" }],
        end: [{ kind: "text", text: "@attacker.example" }],
      },
      more: null,
    });
  });

  test("a 500-character name leaves the domain whole", () => {
    const name = "Langername".repeat(50);
    const shown = senderDisplay({ name, address: "lang@example.com", more: 0 });
    expect(shown).toMatchObject({
      kind: "sender",
      name: { text: name, end: [] },
      address: {
        start: [{ kind: "text", text: "lang" }],
        end: [{ kind: "text", text: "@example.com" }],
      },
    });
  });

  test("no sender reads (no sender)", () => {
    expect(senderDisplay(null)).toEqual({
      kind: "missing",
      text: "(no sender)",
    });
  });
});

describe("senderSpoken", () => {
  test("reads name, address, and further-address count on one line", () => {
    expect(
      senderSpoken(
        senderDisplay({
          name: "Anna Schmidt",
          address: "anna@example.com",
          more: 2,
        }),
      ),
    ).toBe("From Anna Schmidt, anna@example.com and 2 more");
  });

  test("reads an address alone without a comma", () => {
    expect(
      senderSpoken(
        senderDisplay({ name: null, address: "anna@example.com", more: 0 }),
      ),
    ).toBe("From anna@example.com");
  });

  test("reads a missing sender as its placeholder", () => {
    expect(senderSpoken(senderDisplay(null))).toBe("(no sender)");
  });
});

describe("senderTitle", () => {
  test("puts the full name and address on separate lines", () => {
    expect(
      senderTitle(
        senderDisplay({
          name: "Example Shop",
          address: "noreply@icloud.com",
          more: 0,
        }),
      ),
    ).toBe("Example Shop\nnoreply@icloud.com");
  });

  test("includes further addresses after the address", () => {
    expect(
      senderTitle(
        senderDisplay({
          name: "Anna Schmidt",
          address: "anna@example.com",
          more: 2,
        }),
      ),
    ).toBe("Anna Schmidt\nanna@example.com and 2 more");
  });

  test("shows only the address when there is no name or the name matches it", () => {
    expect(
      senderTitle(
        senderDisplay({ name: null, address: "anna@example.com", more: 0 }),
      ),
    ).toBe("anna@example.com");
    expect(
      senderTitle(
        senderDisplay({
          name: "Anna@Example.com",
          address: "anna@example.com",
          more: 1,
        }),
      ),
    ).toBe("anna@example.com and 1 more");
  });

  test("shows only the name when there is no address", () => {
    expect(
      senderTitle(
        senderDisplay({
          name: "Undisclosed recipients",
          address: null,
          more: 0,
        }),
      ),
    ).toBe("Undisclosed recipients");
  });

  test("keeps control and bidi characters neutralized so a name can't fake a line break", () => {
    expect(
      senderTitle(
        senderDisplay({
          name: "Fake\n<ceo@example.com>\u202E",
          address: "x@attacker.example",
          more: 0,
        }),
      ),
    ).toBe("FakeU+000A<ceo@example.com>U+202E\nx@attacker.example");
  });

  test("returns null for a missing sender", () => {
    expect(senderTitle(senderDisplay(null))).toBeNull();
  });
});
