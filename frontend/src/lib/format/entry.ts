import type { Observation } from "#lib/api.js";

/**
 * The words that name a message by one of its entries, as its row does: an
 * import's file name, a collection's source name and folder, or an archive
 * import's label and entry path. They are untrusted text. Null is an import
 * that supplied no file name.
 */
export function entryName(entry: Observation): string | null {
  switch (entry.sourceType) {
    case "manual_import":
      return entry.fileName;
    case "imap_collection":
      return `${entry.source.name}, ${entry.folder}`;
    case "archive_import":
      return `${entry.sourceLabel}, ${entry.entryPath}`;
  }
}
