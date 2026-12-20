import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { MARKER, type Fetch } from "#lib/api.js";

import { startExport } from "./follow";

// Starting an export answers what MailArkiv said. Only a started export has
// the browser fetch its file, through one hidden download link that leaves
// the page again.

const STARTED = {
  export: {
    id: "5Vq0cXJ3m1o4b2s9n8k7aA",
    file_name: "mailarkiv-export-20261206T140322Z.zip",
    file_address: "/api/exports/5Vq0cXJ3m1o4b2s9n8k7aA/file",
    started_at: "2026-12-06T14:03:22.418Z",
    state: "waiting",
    selected: 3,
    done: 0,
    exported: 0,
    left_out: [],
    bytes_sent: 0,
    reason: null,
  },
};

function answer(status: number, body: unknown, { marked = true } = {}): Fetch {
  return async () =>
    new Response(JSON.stringify(body), {
      status,
      headers: {
        "Content-Type": "application/json",
        ...(marked ? { [MARKER]: "1" } : {}),
      },
    });
}

interface Link {
  href: string;
  download: string | null;
  hidden: boolean;
}

let links: Link[];
let steps: string[];

beforeEach(() => {
  links = [];
  steps = [];
  vi.stubGlobal("document", {
    createElement: (tag: string) => {
      const link = {
        tag,
        href: "",
        download: null,
        hidden: false,
        click: () => steps.push("click"),
        remove: () => steps.push("remove"),
      };
      links.push(link);
      return link;
    },
    body: { append: () => steps.push("append") },
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("startExport", () => {
  test("clicks one hidden download link to the file, then removes it", async () => {
    const result = await startExport([17, 12, 9], answer(201, STARTED));
    expect(result).toMatchObject({
      kind: "started",
      export: {
        id: "5Vq0cXJ3m1o4b2s9n8k7aA",
        fileName: "mailarkiv-export-20261206T140322Z.zip",
        state: "waiting",
        selected: 3,
      },
    });
    expect(links).toEqual([
      expect.objectContaining({
        tag: "a",
        href: "/api/exports/5Vq0cXJ3m1o4b2s9n8k7aA/file",
        download: "",
        hidden: true,
      }),
    ]);
    expect(steps).toEqual(["append", "click", "remove"]);
  });

  test.each([
    [400, "too_many_messages"],
    [409, "unknown_message"],
  ] as const)("answers %d %s as refused", async (status, error) => {
    expect(await startExport([17], answer(status, { error }))).toEqual({
      kind: "refused",
      code: error,
    });
    expect(steps).toEqual([]);
  });

  test("answers deleted messages with their IDs, and fetches nothing", async () => {
    expect(
      await startExport(
        [17, 12, 9],
        answer(409, { error: "unknown_message", removed_ids: [17, 9] }),
      ),
    ).toEqual({ kind: "unknown_messages", removed: [17, 9] });
    expect(steps).toEqual([]);
  });

  test("answers failed originals with their rows, and fetches nothing", async () => {
    const row = {
      id: 12,
      content_hash: "a".repeat(64),
      size: 2_000_000,
      processing: "not_processed",
      list_date: "2026-11-06T15:50:52.123Z",
      list_date_is_archive_time: true,
      sender: null,
      subject: null,
      has_attachments: false,
      observation_count: 1,
      latest: {
        source_type: "manual_import",
        observed_at: "2026-11-06T15:50:52.123Z",
        account_email: "admin@example.test",
        file_name: "lost.eml",
      },
    };
    const result = await startExport(
      [17, 12],
      answer(409, {
        error: "originals_unavailable",
        messages: [{ reason: "stored_original_missing", row }],
      }),
    );
    expect(result).toEqual({
      kind: "originals_unavailable",
      messages: [
        {
          reason: "stored_original_missing",
          row: expect.objectContaining({ id: 12, size: 2_000_000 }),
        },
      ],
    });
    expect(steps).toEqual([]);
  });

  test("answers a 401 as session_ended", async () => {
    expect(
      await startExport([17], answer(401, { error: "no_session" })),
    ).toEqual({ kind: "session_ended" });
    expect(steps).toEqual([]);
  });

  test("answers a 201 without the marker as unavailable", async () => {
    expect(
      await startExport([17], answer(201, STARTED, { marked: false })),
    ).toEqual({ kind: "unavailable" });
    expect(steps).toEqual([]);
  });
});
