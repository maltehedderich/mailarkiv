import { readFile } from "node:fs/promises";
import {
  createServer,
  request,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";
import type { AddressInfo } from "node:net";

import { expect, test, type Download, type Page } from "@playwright/test";

import { importRead, largeMail, type MailFile } from "./archive";
import type { TestServer } from "./server";

/**
 * A reverse proxy in front of the test server that can hold, pause, and cut
 * an export's file, and make the export's state unreadable. Everything else
 * passes straight through. Sign in through its origin, which is on localhost
 * too, so the session cookie works.
 *
 * When MailArkiv's file answer breaks off, the gate destroys the browser's
 * socket, so the browser sees no last chunk, as it would with no proxy.
 */
export interface ExportGate {
  origin: string;
  /** How many file requests have reached the gate. */
  readonly files: number;
  /** Holds the next file requests before they reach MailArkiv. */
  holdFile(): void;
  /** Sends held file requests on to MailArkiv. */
  releaseFile(): void;
  /**
   * Stops passing the next file answer to the browser once this many bytes
   * have, and stops reading it from MailArkiv, so MailArkiv's writes block.
   */
  pauseAt(bytes: number): void;
  /** Resolves once a file answer has paused. */
  paused(): Promise<void>;
  /** Lets the paused answer go on. */
  resume(): void;
  /** File bytes passed to the browser so far. */
  readonly sent: number;
  /** Closes both sockets of the file answer, as a dropped network would. */
  cut(): void;
  /** Answers every read of an export's state with a 502 without the marker. */
  failState(): void;
  /** Passes reads of an export's state through again. */
  passState(): void;
  close(): Promise<void>;
}

const FILE = /^\/api\/exports\/[^/]+\/file$/;
const STATE = /^\/api\/exports\/[^/]+$/;

export async function startExportGate(target: string): Promise<ExportGate> {
  const upstream = new URL(target);
  let files = 0;
  let sent = 0;
  let fileGate = Promise.resolve();
  let openFile = () => {};
  let failingState = false;

  let pauseAt: number | null = null;
  let isPaused = false;
  let onPaused: (() => void)[] = [];
  let resumeAnswer = () => {};
  let cutAnswer = () => {};

  function forward(
    incoming: IncomingMessage,
    outgoing: ServerResponse,
    onReply: (reply: IncomingMessage) => void,
  ) {
    const toServer = request(
      {
        host: upstream.hostname,
        port: upstream.port,
        method: incoming.method,
        path: incoming.url,
        headers: incoming.headers,
      },
      onReply,
    );
    toServer.on("error", () => outgoing.destroy());
    incoming.pipe(toServer);
    return toServer;
  }

  function passFile(incoming: IncomingMessage, outgoing: ServerResponse) {
    files += 1;
    void fileGate.then(() => {
      const toServer = forward(incoming, outgoing, (reply) => {
        outgoing.writeHead(reply.statusCode ?? 502, reply.headers);
        let held: Buffer | null = null;
        // The answer pauses once, at this many bytes.
        let limit = pauseAt;
        pauseAt = null;

        const write = (chunk: Buffer) => {
          sent += chunk.length;
          if (!outgoing.write(chunk)) {
            reply.pause();
            outgoing.once("drain", () => {
              if (!isPaused) reply.resume();
            });
          }
        };

        reply.on("data", (chunk: Buffer) => {
          // A chunk already read when the answer paused waits with the rest.
          if (isPaused) {
            held = Buffer.concat([held ?? Buffer.alloc(0), chunk]);
            return;
          }
          if (limit === null || sent + chunk.length <= limit) {
            write(chunk);
            return;
          }
          const room = Math.max(0, limit - sent);
          write(chunk.subarray(0, room));
          held = chunk.subarray(room);
          limit = null;
          isPaused = true;
          reply.pause();
          for (const resolve of onPaused) resolve();
          onPaused = [];
        });
        reply.on("end", () => {
          if (!isPaused) outgoing.end();
        });
        // An answer that ends without its last chunk ends the browser's too.
        reply.on("close", () => {
          if (!reply.complete && !isPaused) outgoing.destroy();
        });

        // The rest flows on, and the handlers above end the browser's answer
        // as MailArkiv's ends.
        resumeAnswer = () => {
          if (!isPaused) return;
          isPaused = false;
          if (held !== null) write(held);
          held = null;
          reply.resume();
        };
      });
      // The browser left, so MailArkiv's next write fails.
      outgoing.on("close", () => {
        if (!outgoing.writableFinished) toServer.destroy();
      });
      cutAnswer = () => {
        isPaused = false;
        outgoing.destroy();
        toServer.destroy();
      };
    });
  }

  const proxy = createServer((incoming, outgoing) => {
    const path = new URL(incoming.url ?? "/", "http://gate").pathname;
    if (incoming.method === "GET" && FILE.test(path)) {
      passFile(incoming, outgoing);
      return;
    }
    if (incoming.method === "GET" && STATE.test(path) && failingState) {
      // A proxy's own error page: an answer, but not MailArkiv's.
      outgoing.writeHead(502, { "Content-Type": "text/html" });
      outgoing.end("<h1>502 Bad Gateway</h1>");
      return;
    }
    forward(incoming, outgoing, (reply) => {
      outgoing.writeHead(reply.statusCode ?? 502, reply.headers);
      reply.pipe(outgoing);
    });
  });

  await new Promise<void>((resolve) =>
    proxy.listen(0, "127.0.0.1", () => resolve()),
  );
  // A server listening on a TCP port always reports an AddressInfo.
  const { port } = proxy.address() as AddressInfo;

  return {
    origin: `http://localhost:${port}`,
    get files() {
      return files;
    },
    get sent() {
      return sent;
    },
    holdFile() {
      fileGate = new Promise((resolve) => (openFile = resolve));
    },
    releaseFile: () => openFile(),
    pauseAt(bytes) {
      pauseAt = bytes;
    },
    paused: () =>
      isPaused
        ? Promise.resolve()
        : new Promise<void>((resolve) => onPaused.push(resolve)),
    resume: () => resumeAnswer(),
    cut: () => cutAnswer(),
    failState() {
      failingState = true;
    },
    passState() {
      failingState = false;
    },
    close: () =>
      new Promise<void>((resolve, reject) => {
        openFile();
        proxy.closeAllConnections();
        proxy.close((error) => (error ? reject(error) : resolve()));
      }),
  };
}

/** The size of each message in an export the gate pauses. */
export const MAIL_SIZE = 2_000_000;

/** Where the gate pauses a file: inside its first message. */
export const PAUSE_AT = 65_536;

/**
 * Enough synthetic mail that MailArkiv can't finish the file into the socket
 * buffers while the gate pauses it. On loopback those buffers took about
 * 10 MB here, so more than the largest receive and send buffers together.
 */
export async function mailPastBuffers(): Promise<MailFile[]> {
  const count = Math.ceil((await bufferLimit()) / MAIL_SIZE) + 2;
  return Array.from({ length: count }, (_, index) =>
    largeMail(index + 1, MAIL_SIZE),
  );
}

async function bufferLimit(): Promise<number> {
  const largest = async (name: string) =>
    Number(
      (await readFile(`/proc/sys/net/ipv4/${name}`, "utf8"))
        .trim()
        .split(/\s+/)[2],
    );
  try {
    return (await largest("tcp_rmem")) + (await largest("tcp_wmem"));
  } catch {
    // No /proc, as on macOS, whose buffers grow to 4 MB each by default.
    return 16 << 20;
  }
}

/**
 * Waits until MailArkiv still sends the export but writes nothing more,
 * because the buffers between it and the paused gate are full. Reads go to
 * origin, MailArkiv's own, so a gate that fails state reads doesn't matter.
 */
export async function waitUntilBlocked(
  page: Page,
  origin: string,
  id: string,
  total: number,
): Promise<void> {
  let last = -1;
  await expect
    .poll(
      async () => {
        const answer = await page.request.get(`${origin}/api/exports/${id}`);
        const { export: record } = (await answer.json()) as {
          export: { state: string; bytes_sent: number };
        };
        const steady = record.bytes_sent === last;
        last = record.bytes_sent;
        return steady && record.state === "sending"
          ? "blocked"
          : `${record.state} after ${record.bytes_sent} bytes`;
      },
      { intervals: [500], timeout: 20_000 },
    )
    .toBe("blocked");
  expect(last).toBeLessThan(total);
}

/**
 * Exports a page of large messages and returns once the gate holds the file
 * partway and MailArkiv is blocked writing it. The page must be signed in
 * through the gate's origin.
 */
export async function startPausedExport(
  page: Page,
  server: TestServer,
  gate: ExportGate,
): Promise<Download> {
  test.setTimeout(120_000);
  await importRead(page, server, await mailPastBuffers());
  await page.reload();
  await page.getByRole("checkbox", { name: "Select this page" }).check();

  gate.pauseAt(PAUSE_AT);
  const started = page.waitForResponse(
    (answer) =>
      answer.url().endsWith("/api/exports") &&
      answer.request().method() === "POST",
  );
  const saved = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export", exact: true }).click();
  const { export: record } = (await (await started).json()) as {
    export: { id: string; selected: number };
  };
  const download = await saved;
  await gate.paused();
  await expect(
    page.getByRole("region", { name: "Notifications" }).getByRole("listitem"),
  ).toContainText("Sending");
  await waitUntilBlocked(
    page,
    server.origin,
    record.id,
    record.selected * MAIL_SIZE,
  );
  return download;
}
