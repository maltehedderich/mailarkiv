import { connect, type Socket } from "node:net";
import { connect as connectTls } from "node:tls";

import { expect, type Page, type Route } from "@playwright/test";

import type { TestServer } from "./server";

// What the specs with mail servers share: adding one, and delivering as it.

const REPLY_TIMEOUT_MS = 10_000;

/**
 * Adds a mail server at 127.0.0.1 through the API, and returns the part of its
 * address before the @.
 */
export async function addMailServer(
  page: Page,
  server: TestServer,
  name: string,
): Promise<{ id: number; address: string }> {
  const response = await page.request.post(
    `${server.origin}/api/sources/smtp`,
    { data: { name, networks: ["127.0.0.1"] } },
  );
  expect(response.status(), name).toBe(201);
  return (await response.json()) as { id: number; address: string };
}

/**
 * Delivers one message as a mail server does, over STARTTLS, and fails unless
 * MailArkiv confirms it. An empty sender is what a bounce has. The message
 * must end in CR LF, as every message does over SMTP.
 */
export async function deliver(
  server: TestServer,
  delivery: { address: string; sender: string; message: string },
): Promise<void> {
  if (!delivery.message.endsWith("\r\n")) {
    throw new Error("the message doesn't end in CR LF");
  }
  await connected(server, async (plain, encrypt) => {
    await answer(plain, "220");
    const socket = await encrypt();
    await send(socket, `MAIL FROM:<${delivery.sender}>`, "250");
    await send(socket, recipient(delivery.address), "250");
    await send(socket, "DATA", "354");
    // A dot at the start of a line is doubled, so it can't end the message.
    const stuffed = delivery.message.replace(/^\./gm, "..");
    await send(socket, `${stuffed}.`, "250");
    await send(socket, "QUIT", "221");
  });
}

/** Fails unless MailArkiv refuses this address, so the sender tries again. */
export async function expectRefused(
  server: TestServer,
  address: string,
): Promise<void> {
  await connected(server, async (plain, encrypt) => {
    await answer(plain, "220");
    const socket = await encrypt();
    await send(socket, "MAIL FROM:<anna@example.test>", "250");
    await send(socket, recipient(address), "451 4.7.1 Address not accepted.");
  });
}

/** Fails unless MailArkiv refuses a delivery that never asks for encryption. */
export async function expectEncryptionRequired(
  server: TestServer,
): Promise<void> {
  await connected(server, async (plain) => {
    await answer(plain, "220");
    await send(plain, "EHLO mail.example.test", "250");
    await send(plain, "MAIL FROM:<anna@example.test>", "451 4.7.0");
  });
}

/** Fails unless MailArkiv turns a connection from 127.0.0.1 away. */
export async function expectTurnedAway(server: TestServer): Promise<void> {
  await connected(server, (plain) =>
    answer(plain, "421 4.7.1 Not accepted from this network."),
  );
}

/**
 * Answers the page's reads of Status as if every mail server were quiet, and
 * the certificate files couldn't be used, and the certificate had expired, with
 * a refusal of each kind that a source is known for. A quiet source needs 24
 * hours, and a certificate needs files that this server doesn't have.
 */
export async function answerWithSmtpProblems(route: Route): Promise<void> {
  const response = await route.fetch();
  const status = await response.json();
  const at = status.started_at;
  const name = "Postfix in the main office, behind the second gateway";
  status.smtp = {
    intake: "listening",
    quiet: [
      { id: 1, name, last_delivery_at: at, since: at },
      { id: 2, name: "Exchange", last_delivery_at: null, since: at },
    ],
    refused: [
      {
        reason: "unknown_address",
        source_id: null,
        source_name: null,
        count: 41,
        last_at: at,
      },
      ...["network_not_allowed", "interrupted", "storage_full"].map(
        (reason) => ({
          reason,
          source_id: 1,
          source_name: name,
          count: 1204,
          last_at: at,
        }),
      ),
    ],
    turned_away: {
      count: 1204,
      last_at: at,
      last_address: "2001:db8:1234:5678:9abc:def0:1234:5678",
    },
    certificate_problem: { since: at },
    certificate_expiry: { expires_at: at, expired: true },
  };
  await route.fulfill({ response, json: status });
}

/** Answers the page's reads of Sources as if every mail server were quiet. */
export async function answerWithQuietSources(route: Route): Promise<void> {
  const response = await route.fetch();
  const answer = await response.json();
  for (const source of answer.sources ?? [answer]) {
    if ("quiet" in source) source.quiet = true;
  }
  await route.fulfill({ response, json: answer });
}

function recipient(address: string): string {
  return `RCPT TO:<${address}@archive.example.test>`;
}

/** Runs talk on a new connection, which encrypt moves to TLS. */
async function connected(
  server: TestServer,
  talk: (plain: Socket, encrypt: () => Promise<Socket>) => Promise<void>,
): Promise<void> {
  const port = server.smtpPort();
  if (port === null) throw new Error("the server has no SMTP port");
  const plain = connect(port, "127.0.0.1");
  let socket: Socket = plain;
  try {
    await talk(plain, async () => {
      await send(plain, "EHLO mail.example.test", "250");
      await send(plain, "STARTTLS", "220");
      // The certificate is a temporary one that nothing vouches for.
      socket = connectTls({ socket: plain, rejectUnauthorized: false });
      await send(socket, "EHLO mail.example.test", "250");
      return socket;
    });
  } finally {
    socket.destroy();
    plain.destroy();
  }
}

/** Sends one line and waits for the reply, which must start like this. */
async function send(socket: Socket, line: string, start: string) {
  const answered = answer(socket, start);
  socket.write(`${line}\r\n`);
  await answered;
}

/** Reads one reply, whose last line has a space after its code. */
function answer(socket: Socket, start: string): Promise<void> {
  return new Promise((resolve, reject) => {
    let text = "";
    const end = (error?: Error) => {
      clearTimeout(timer);
      socket.off("data", onData);
      socket.off("error", end);
      socket.off("close", onClose);
      if (error === undefined) resolve();
      else reject(error);
    };
    const onData = (chunk: Buffer) => {
      text += chunk.toString("utf8");
      if (!/^\d{3} .*\r\n$/m.test(text)) return;
      end(
        text.startsWith(start)
          ? undefined
          : new Error(`expected ${start}, got ${text}`),
      );
    };
    const onClose = () => end(new Error(`closed before ${start}: ${text}`));
    const timer = setTimeout(
      () => end(new Error(`no ${start} within ${REPLY_TIMEOUT_MS} ms`)),
      REPLY_TIMEOUT_MS,
    );
    socket.on("data", onData);
    socket.on("error", end);
    socket.on("close", onClose);
  });
}
