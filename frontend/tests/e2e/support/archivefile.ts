import { execFile } from "node:child_process";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { promisify } from "node:util";

// Archive files for `mailarkiv import`, packed from a folder by the system's
// tar, as an operator would pack one.

export interface ArchiveEntry {
  /** The entry's path inside the archive, with / between folders. */
  path: string;
  content: Buffer;
}

export interface ArchiveFile {
  path: string;
  /** Removes the file and the folder it was packed from. */
  remove(): Promise<void>;
}

/** Packs the entries into a new .tar.gz named name, with `tar -czf`. */
export async function packTarGz(
  name: string,
  entries: ArchiveEntry[],
): Promise<ArchiveFile> {
  const dir = await mkdtemp(join(tmpdir(), "mailarkiv-e2e-archive-"));
  const remove = () => rm(dir, { recursive: true, force: true });
  try {
    const tree = join(dir, "tree");
    for (const { path, content } of entries) {
      const file = join(tree, ...path.split("/"));
      await mkdir(dirname(file), { recursive: true });
      await writeFile(file, content);
    }
    const path = join(dir, name);
    const tops = [...new Set(entries.map((entry) => entry.path.split("/")[0]))];
    // macOS's tar would add a ._ file beside each file that has extended
    // attributes, and those names end in .eml too.
    await promisify(execFile)("tar", ["-czf", path, "-C", tree, ...tops], {
      env: { ...process.env, COPYFILE_DISABLE: "1" },
    });
    return { path, remove };
  } catch (error) {
    await remove();
    throw error;
  }
}
