# Maintaining the docs

Read this before you change the operator guide in `docs/operator/`. An operator who has never seen the code should be able to do what they came for, and tell that it worked, without asking us. The code and the ADRs are the source of truth, and the [writing rules](../AGENTS.md#writing) apply.

Readers see these pages as the "MailArkiv documentation", or "Docs" for short. Don't write "operator guide" where they can see it, in a page, the site, the app, or the README.

## Choose the page

Start from [`index.md`](operator/index.md), and change the page that has the topic before you add a new one. Each page does one of four jobs:

| Kind        | What it holds                                                     | Example                                        |
| ----------- | ----------------------------------------------------------------- | ---------------------------------------------- |
| How-to      | The steps to get something done, and how to tell that it worked   | [Upgrade](operator/upgrade.md)                 |
| Reference   | Every value, in tables, in the product's own words                | [Export file format](operator/export-file.md)  |
| Explanation | What MailArkiv does and why, and what that means for the operator | [Processing](operator/processing.md)           |
| Lookup      | What the operator sees, what it means, and a link to the fix      | [Troubleshooting](operator/troubleshooting.md) |

When a page grows a second job, split it. [Export messages](operator/export.md) says how to make and check an export, and [Export file format](operator/export-file.md) lists its fields.

## Write the page

- **Opening:** say what the page covers and when to read it. Search engines show this paragraph, and many operators arrive from one, so the page must make sense alone.
- **Title:** start a how-to's title with a verb, as in "Export messages", and use words that someone would search for. The menu in `index.md` has the same title.
- **Headings:** name the task or the thing, such as "Go back to the previous version". An operator should find their way from the headings alone. Rename one only when it misleads, because other websites may link to it.
- **File name:** it's the page's address on the site, so `key.md` is at `/key`. The app's help links in released versions open `/key`, `/imap`, `/smtp`, `/smtp-microsoft-365`, and `/google-mailboxes`, so `docs:check` requires those pages. When you rename or remove any other page, add a line to [`_redirects`](site/static/_redirects) that leads from its old address to the page that has the topic now, such as `/old /new 301`.
- **Steps:** start with what the operator needs, and end with how to tell it worked and what to do if it didn't. Put a warning before the step it's about. Give the commands for both the container and the Linux service if they differ.
- **Versions:** describe what `main` does. If the newest release doesn't have it yet, say so, as in "after 2026.12.9".
- **Editions:** start whatever only the enterprise edition has with `**Enterprise edition.**`: a page's opening, a section's first paragraph, or a table cell. The site shows these words as a badge. A page that has them in its opening also needs them in its entry in `index.md`, and `docs:build` stops when only one of the two has them.
- **Markdown:** pages must also read well on GitHub, so use nothing that only the site understands, and link to other pages with a relative path and `.md`.

## Show commands and their output

- Run every command on a build of `main`, and write from what you saw. If you can't run one, as with Exchange Server, say so in the pull request.
- After a step that can fail, show what the operator sees when it worked, and say what to do if they see something else. [Real addresses in a container](operator/smtp.md#real-addresses-in-a-container) is a good example.
- Write what the operator must replace in capitals, such as `VERSION`, and say so before the block. Use `example.test` and `192.0.2.0/24` for hosts and addresses.
- Put commands in `sh` blocks and output in separate `text` blocks, because **Copy** on the site takes the whole block.

Two scripts repeat the steps of some pages but don't read them, so change both together and run the script's test:

| Script                        | Pages                                                                                                                        | Test                    |
| ----------------------------- | ---------------------------------------------------------------------------------------------------------------------------- | ----------------------- |
| `scripts/smoke-test-image.sh` | [Container image](operator/container.md), [Back up the archive](operator/backup.md), [Restore a backup](operator/restore.md) | `mise run image:test`   |
| `scripts/postfix-test.sh`     | [Connect Postfix](operator/smtp-postfix.md)                                                                                  | `mise run postfix:test` |

Both tests need `mise run image:build` first.

The app shows the steps of [Connect Microsoft 365](operator/smtp-microsoft-365.md) on a source's page, from [`Microsoft365Steps.svelte`](../frontend/src/lib/components/Microsoft365Steps.svelte), and fills in Microsoft's networks from [`microsoft-365.ts`](../frontend/src/lib/sources/microsoft-365.ts). Change them together.

## Explain errors, states, and log lines

When you add or reword a message, a state, or a log line:

1. Update its row in [Troubleshooting](operator/troubleshooting.md), in the exact words the operator sees. `docs:check` compares those words with the code only in columns headed `category`, `cause`, `msg`, or "What you see".
2. On the page that has the topic, say what caused it, how to confirm that, what to change, and how to tell that it's fixed.

## Before you finish

Run `mise run docs:build`, which checks how pages are written, and `mise run docs:check`, which compares them with the code. When you find another rule that a program can check, add it to [`guide.server.ts`](site/src/lib/guide.server.ts) or [`check.ts`](site/check.ts) instead of this file.

Neither can tell whether a page helps. Give a new page or a changed procedure to someone who hasn't seen the change, or to an agent that gets only `docs/operator/`. Ask the operator's question, and let them find the page and follow it without help. Change the page wherever they guessed, went back, or got it wrong.
