import type { Sender } from "#lib/api.js";

import { formatCount } from "./count.js";
import { displayParts, type DisplayText } from "./untrusted.js";

export type SenderDisplay =
  | {
      kind: "sender";
      /** Cut at its end. Null when the address shows alone. */
      name: DisplayText | null;
      /** Cut before its @, so the domain stays in view. */
      address: DisplayText | null;
      /** Further From addresses, such as "and 2 more". Null when none. */
      more: string | null;
    }
  | { kind: "missing"; text: string };

/**
 * A row's sender. A name can hold "@" and "<", so it never shares a part with
 * the address, and only the parts' styles show where the name ends.
 */
export function senderDisplay(sender: Sender | null): SenderDisplay {
  if (sender === null || (sender.name === null && sender.address === null)) {
    return { kind: "missing", text: "(no sender)" };
  }
  const { name, address } = sender;
  const sameAsAddress =
    name !== null &&
    address !== null &&
    name.toLowerCase() === address.toLowerCase();
  return {
    kind: "sender",
    name: name === null || sameAsAddress ? null : displayParts(name),
    address: address === null ? null : splitAddress(address),
    more: sender.more > 0 ? `and ${formatCount(sender.more)} more` : null,
  };
}

/** One line for screen readers, so a cut address doesn't read as two words. */
export function senderSpoken(shown: SenderDisplay): string {
  if (shown.kind === "missing") return shown.text;
  const who = [shown.name?.text, shown.address?.text]
    .filter(Boolean)
    .join(", ");
  return shown.more === null ? `From ${who}` : `From ${who} ${shown.more}`;
}

/**
 * Full sender for a row's hover title. Control characters are already codes,
 * so the name can't contain a line break, which separates it from the address.
 */
export function senderTitle(shown: SenderDisplay): string | null {
  if (shown.kind === "missing") return null;
  const address =
    shown.address === null
      ? null
      : shown.more === null
        ? shown.address.text
        : `${shown.address.text} ${shown.more}`;
  if (shown.name !== null && address !== null) {
    return `${shown.name.text}\n${address}`;
  }
  if (shown.name !== null) {
    return shown.more === null
      ? shown.name.text
      : `${shown.name.text} ${shown.more}`;
  }
  return address;
}

// The last @, because a quoted local part such as "ceo@example.com" can hold
// one, and a domain can't.
function splitAddress(address: string): DisplayText {
  const at = address.lastIndexOf("@");
  if (at === -1) return displayParts(address);
  return displayParts(address.slice(0, at), address.slice(at));
}
