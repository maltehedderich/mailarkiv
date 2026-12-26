# Imports and what a result means

You can import single `.eml` files in the browser. This page says which files MailArkiv accepts and what each result means: Archived, Already archived, Restored, Refused, Failed, or Unconfirmed. Read it when an import didn't end the way you expected.

Administrators import one file at a time, up to 150 MB, which here means 150,000,000 bytes. MailArkiv refuses a file that is empty, over the limit, or doesn't start with a mail header line. It doesn't reject or change a file for any other defect. An mbox file passes the check and is stored as one message.

Every import ends in one of six results:

| Result           | What it means                                                                                                                                                                            |
| ---------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Archived         | The message is stored. The original bytes and the catalog entry were flushed to disk before the server answered, so a crash or power loss after this result loses neither                |
| Already archived | The same bytes were archived before. The import was added to the message's history, and no second copy was stored                                                                        |
| Restored         | The same bytes arrived while the stored original was missing or damaged. The stored copy was replaced from this file and flushed to disk like an Archived one                            |
| Refused          | The file is empty, over the limit, or has no mail header line. Nothing was stored                                                                                                        |
| Failed           | The import didn't finish, and the file is not archived. The status screen and the log say why                                                                                            |
| Unconfirmed      | The browser got no answer from MailArkiv, for example after a dropped connection or a proxy timeout. The file may be archived. Importing it again is safe and never stores a second copy |

The guarantee behind Archived and Restored holds only on a filesystem that honors flush requests.

Before a download starts, the server checks the stored original against its content hash. If the file is missing or damaged, the page shows "This message wasn't downloaded" in a notification instead of saving anything, and the failure appears on the status screen and in the log. Importing the same file again restores the original.

To bring in a whole export from another archiver, see [Importing an archive file](import-archive.md).
