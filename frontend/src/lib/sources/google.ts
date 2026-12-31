/** The page Google sends the browser back to, which the server names too. */
const RETURN_PATH = "/sources/google";

/** The return address to register in the client at Google, exactly so. */
export function returnAddress(origin: string): string {
  return origin + RETURN_PATH;
}

/**
 * Whether Google takes a return address on this origin: HTTPS on a domain name,
 * or this computer. A name that isn't public, such as `mail.internal`, passes
 * here, because only Google's list tells which are.
 */
export function googleAccepts(origin: string): boolean {
  const { protocol, hostname } = new URL(origin);
  if (["localhost", "127.0.0.1", "[::1]"].includes(hostname)) return true;
  const isAddress = /^[\d.]+$/.test(hostname) || hostname.startsWith("[");
  return protocol === "https:" && hostname.includes(".") && !isAddress;
}
