# The IMAP password key

The key is a small file that encrypts the saved IMAP passwords, the access to [Google mailboxes](google-mailboxes.md), and the secret of the Google client. You need it only to collect mail [over IMAP](imap.md) or from Google. Read this page to create the key, back it up, or replace it, or when the server doesn't start with cause `key`.

The key file must be outside the data directory. The setup for [the container](container.md) and for [a host](linux-service.md#set-up-the-server) creates the key before the server starts, and the shipped Compose file and systemd unit name it. To add a key to a service that runs without one, run the setup's `key create` step, remove the `ExecStart` lines from your drop-in, and restart the service.

The key command refuses to overwrite an existing file and creates new files with mode 0600. To print a new key to standard output instead of writing a file, for example to paste into a secret store or pipe into a container secret, run `mailarkiv key create --stdout`. Keep the key readable only by the service user, and back it up separately from the archive. Anyone who can read both the key and the archive can read the saved IMAP passwords and open the Google mailboxes. Paths inside the data directory, including symbolic links into it, are refused; hard links into it are not detected.

You can also pass the key file path in `MAILARKIV_KEY_FILE` instead of `--key-file`; `--key-file` takes precedence when both are set. `serve` accepts a key line ending in `\n`, `\r\n`, or no trailing newline.

Once the server runs with the key, you can [add a mailbox](imap.md#add-a-mailbox).

Without `--key-file` or `MAILARKIV_KEY_FILE`, as after [taking the key out of the service](linux-service.md#changing-the-service), Sources explains that collection needs the key. No mail is collected and no mailbox can be added, but imports and downloads still work. Startup logs `collection unavailable` with reason `no key file given`.

If the key is lost, every source's IMAP password must be saved again. To replace it, stop the server, create a key at a new path outside the data directory, and start with that path. Each source shows **Needs attention** until you save its password again. Archived messages remain available. There is no command to re-encrypt saved passwords under a new key.

For Google mailboxes, enter the client again under **Sources → Add a Google mailbox**, then press **Connect again** on each source's page.

For development, `mise run dev` uses `.data/dev` for the archive and `.data/mailarkiv.key` for its key. It creates the key if missing and reuses it on later starts.
