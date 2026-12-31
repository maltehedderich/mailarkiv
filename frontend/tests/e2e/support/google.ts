import { spawn } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

import { readAddress, stopProcess } from "./imap";

const BINARY = fileURLToPath(
  new URL("../../../../bin/googletestserver", import.meta.url),
);

/** The OAuth client the stand-in knows. Synthetic. */
export const GOOGLE_CLIENT = {
  id: "1234.apps.googleusercontent.com",
  secret: "synthetic-client-secret-4d1a",
} as const;

export const GOOGLE_USER = "ben@example.test";

/** The folder with all mail, as a German account names it. */
export const ALL_MAIL = "[Gmail]/Alle Nachrichten";

export interface GoogleServer {
  /** What the MailArkiv server built with fault points takes to use it. */
  setting: string;
  /** The test CA, for the MailArkiv server's SSL_CERT_FILE. */
  caFile: string;
  /** Ends every access granted so far, as a new password at Google does. */
  withdraw(): Promise<void>;
  stop(): Promise<void>;
}

/**
 * Starts the stand-ins for Google: the sign-in page, on 127.0.0.1 so the browser
 * treats it as another site than MailArkiv, and GOOGLE_USER's mailbox.
 */
export async function startGoogle(messages: number): Promise<GoogleServer> {
  const dir = await mkdtemp(join(tmpdir(), "mailarkiv-e2e-google-"));
  const caFile = join(dir, "ca.pem");
  const child = spawn(
    BINARY,
    [
      ["--ca-out", caFile],
      ["--user", GOOGLE_USER],
      ["--client-id", GOOGLE_CLIENT.id],
      ["--client-secret", GOOGLE_CLIENT.secret],
      ["--messages", String(messages)],
    ].flat(),
    { stdio: ["ignore", "pipe", "pipe"] },
  );
  const stop = async () => {
    await stopProcess(child);
    await rm(dir, { recursive: true, force: true });
  };

  let setting: string;
  try {
    setting = await readAddress(child);
  } catch (error) {
    await stop();
    throw error;
  }
  const origin = setting.slice(0, setting.indexOf(","));
  return {
    setting,
    caFile,
    withdraw: async () => {
      const { status } = await fetch(`${origin}/withdraw`, { method: "POST" });
      if (status !== 204) throw new Error(`withdraw answered ${status}`);
    },
    stop,
  };
}
