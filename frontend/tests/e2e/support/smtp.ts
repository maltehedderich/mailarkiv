import { connect, type Socket } from "node:net";
import { connect as connectTls } from "node:tls";

import { expect, type Page } from "@playwright/test";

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
  const port = server.smtpPort();
  if (port === null) throw new Error("the server has no SMTP port");
  if (!delivery.message.endsWith("\r\n")) {
    throw new Error("the message doesn't end in CR LF");
  }

  const plain = connect(port, "127.0.0.1");
  let socket: Socket = plain;
  try {
    await answer(plain, "220");
    await send(plain, "EHLO mail.example.test", "250");
    await send(plain, "STARTTLS", "220");
    // The certificate is a temporary one that nothing vouches for.
    socket = connectTls({ socket: plain, rejectUnauthorized: false });
    await send(socket, "EHLO mail.example.test", "250");
    await send(socket, `MAIL FROM:<${delivery.sender}>`, "250");
    await send(
      socket,
      `RCPT TO:<${delivery.address}@archive.example.test>`,
      "250",
    );
    await send(socket, "DATA", "354");
    // A dot at the start of a line is doubled, so it can't end the message.
    const stuffed = delivery.message.replace(/^\./gm, "..");
    await send(socket, `${stuffed}.`, "250");
    await send(socket, "QUIT", "221");
  } finally {
    socket.destroy();
    plain.destroy();
  }
}

/** Sends one line and waits for the reply, which must have this code. */
async function send(socket: Socket, line: string, code: string) {
  const answered = answer(socket, code);
  socket.write(`${line}\r\n`);
  await answered;
}

/** Reads one reply, whose last line has a space after its code. */
function answer(socket: Socket, code: string): Promise<void> {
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
        text.startsWith(code)
          ? undefined
          : new Error(`expected ${code}, got ${text}`),
      );
    };
    const onClose = () => end(new Error(`closed before ${code}: ${text}`));
    const timer = setTimeout(
      () => end(new Error(`no ${code} within ${REPLY_TIMEOUT_MS} ms`)),
      REPLY_TIMEOUT_MS,
    );
    socket.on("data", onData);
    socket.on("error", end);
    socket.on("close", onClose);
  });
}
