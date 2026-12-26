# When copies can't be delivered

A mail server keeps the copies that it can't deliver to MailArkiv, but only for a limited time. This page says how long that is for Postfix, Exchange Server, and Exchange Online, and where a copy goes afterwards. Read it when you set up SMTP, after an outage, or when a source shows **Quiet**.

MailArkiv answers "archived" only once a message is on disk. While it's down, or can't store a message, the mail server keeps the copy and tries again for a limited time:

| Mail server     | Keeps trying for                                                                                           | Then                                                 |
| --------------- | ---------------------------------------------------------------------------------------------------------- | ---------------------------------------------------- |
| Postfix         | [5 days](https://www.postfix.org/postconf.5.html#maximal_queue_lifetime)                                   | Drops the copy. Only its own log shows it            |
| Exchange Server | [2 days](https://learn.microsoft.com/en-us/exchange/policy-and-compliance/journaling/journaling)           | Sends the report to the alternate journaling mailbox |
| Exchange Online | [Up to 24 hours](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) | Sends the report to the alternate journaling mailbox |

**Exchange Server and Microsoft 365 need an alternate journaling mailbox.** Without one, a report that expires is lost. Use a mailbox that nobody reads mail in, on a server that doesn't depend on MailArkiv. For Microsoft 365, it can't be an Exchange Online mailbox. Reports arrive there inside a non-delivery message. To archive them, open that message, save the attached report as an `.eml` file, and [import it](import-files.md) in the browser. Don't import the non-delivery message itself: MailArkiv would archive it as an ordinary message, with the report as an attachment.

**After a long outage,** Postfix can wait more than an hour before it tries again. `sudo postqueue -f` makes it try at once, and `postqueue -p` shows what is still queued. If messages stay there, run it again after a minute: a try that was already under way when MailArkiv came back can fail and hold up the rest. A copy that is delivered twice is stored once.

**Quiet:** a source without a delivery for 24 hours, or without any since it was added a day ago, shows **Quiet** and adds 1 to the problem count. That can be normal, such as on a weekend. If mail should have arrived, check the mail server's queue and log before the times in the table run out. Sources also turn quiet while intake is off, until you remove them. After you correct a server clock that was ahead, a source can show **Quiet** until its next delivery.
