# Check integrity

**Check integrity** reads every stored original and compares it with its hash, so you learn about lost or changed files while you still have a good backup. Run it after a [restore](restore.md), after a disk or filesystem problem, and now and then. This page also says what to do about a missing, damaged, or unreferenced original.

On the status screen, under **Integrity**, press **Check integrity**. MailArkiv then:

- Checks that the catalog is consistent in itself.
- Looks for unreferenced originals: files under `blobs/` that no message uses.
- Reads the original of every message and compares its bytes with its hash.

The check changes nothing. It runs in the background, one at a time, so you can leave the page, and capture, search, and downloads go on. The screen shows how many originals it has checked. It reads every original once, so its duration depends on the archive's size and the disk. Mail that arrives or is deleted during the check causes no findings.

What it finds joins **Problems** on the status screen:

| Finding               | What it means                                                           | Next step                                                                                              |
| --------------------- | ----------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| Missing original      | The message's stored file is gone                                       | Import the original again, or delete the message if it was deleted on purpose, such as during a backup |
| Damaged original      | The stored file can't be read, or its bytes don't match its hash        | The same as for a missing original                                                                     |
| Unreferenced original | A stored file that no message uses, usually left by a crash             | None. Importing the same file again uses it                                                            |
| Catalog damaged       | The catalog can't be read in full, or its entries contradict each other | Stop the server and [restore](restore.md) the latest backup                                            |

A missing or damaged original shows its message's ID, capture date, size, and hash. The ID opens the message, with **Delete** and **History**. To get the original from an older backup, extract the file named by the hash and import it. For the hash `38f912ff…`, the file is under `blobs/38/f9/`:

```sh
tar -xf /srv/backup/mailarkiv-2026-12-21.tar --wildcards 'blobs/38/f9/38f912ff*'
```

The results stay until the next check finishes or the server restarts, and the log keeps them. If a damaged catalog keeps a check from reading some originals, the earlier findings about them stay. Deleting the message, or importing its original again in the browser, takes a finding off at once. The screen lists the first 100 findings and counts all of them. The log lists the first 1,000 of each check.

If the check can't read the catalog, `blobs/`, or a directory in it, it stops and says why. Earlier findings then stay:

- `MailArkiv isn't allowed to read all of the stored originals.` Fix the permissions on the storage location.
- `The folder with the stored originals is missing or isn't a folder.` Check that the storage location is mounted.
- `Reading the catalog or the stored originals failed.` Check the disk and the server log, then check again.
