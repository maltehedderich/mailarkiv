# The status screen

The status screen shows whether MailArkiv works and what went wrong since the server started. Read this page to learn what each section means, and what the number beside **Status** counts.

It shows the latest start, what recovery and the latest [integrity check](integrity.md) found, and every capture, recovery, download, search, and index failure since that start. Each signed-in page shows how many problems the status screen lists. A restart clears the failures from the screen, and the log keeps them.

Times on this and every other screen are in your browser's time zone. Point at a time to see its UTC offset, for example to find it in [the log](logs.md), which uses the server's time zone. Releases up to 2026.12.10 show the offset beside most times.

It opens with three counts under **Archive**:

- **Captured:** the messages in the archive. A deleted message leaves this count at once, even while its cleanup is pending.
- **Indexed:** the messages search can find. During a rebuild it counts what the old index holds, because searches still use that one, and during the first build it grows with the index being built. It reads Unknown while search is Unavailable or Needs rebuild.
- **Couldn't be read:** the messages [processing](processing.md) couldn't read. Search never finds them.

Once nothing waits to be processed or indexed, Indexed and Couldn't be read add up to Captured.

Its **Search** section shows:

- The search state: Available, Unavailable with the next start time, or Needs rebuild with its cause and since when.
- The indexing state: Up to date, Catching up, Building or Rebuilding with progress, Paused with the free space, or Stopped while search is Unavailable or Needs rebuild.
- How many messages wait to be indexed, and how many times the search process restarted since the server started.
- **Rebuild index**, unless search is Unavailable, a rebuild is running, or the first index is still being built.

Its **Processing** section counts messages Not processed yet, Processed with problems, and [Waiting to be read again](processing.md#reading-messages-again-after-an-upgrade). A message that waits also counts by its earlier result. While [deletions](delete.md) are pending, it counts them and any stored originals their cleanup couldn't remove.

Its **SMTP intake** section says whether MailArkiv is Listening for [mail servers](smtp.md) or Off. While it listens, **Connections turned away** counts connections from networks that no source allows, with the time and address of the latest. Scanners try every open mail port, so these aren't problems. A restart sets the count back to 0.

Its **License** section shows only in the enterprise edition. It gives the last day of [the license](enterprise-license.md), and warns from 30 days before it. It also says when the license has expired, when its file can't be used, and when no license file is set.

What goes wrong with SMTP is listed under **Problems**, with what to do about it:

- **Refused deliveries,** one entry for each reason and source, with a count and the last time: Unknown address, Network not allowed, No encryption, Encryption failed, Delivery interrupted, Storage full, Storage write failed, or Catalog write failed. The mail server keeps such a message and [tries again](smtp-outages.md). A restart clears these entries. In releases after 2026.12.9, the page of a source that [waits for its first delivery](smtp.md#wait-for-the-first-delivery) shows them too.
- **Quiet:** each source without a delivery [for 24 hours](smtp-outages.md), until its next delivery or its removal.
- **Certificate not loaded:** [your certificate's files](smtp-certificate.md) changed and can't be used. MailArkiv keeps the earlier certificate until they can.
- **Certificate expires soon** or **Certificate expired:** [your certificate](smtp-certificate.md) wasn't renewed in time, or the new files didn't reach MailArkiv.

The problem count adds each failure, each missing, damaged, or unreferenced original, a damaged catalog, each source with a problem, each quiet SMTP source, and each entry of refused deliveries, plus 1 while your certificate's files can't be used, 1 while it expires soon or has expired, 1 while search is Unavailable or Needs rebuild, 1 while indexing is Paused, and 1 while [the license](enterprise-license.md) expires within 30 days, has expired, or can't be used. A message whose original is missing or damaged counts once, however often that was noticed. Above 999, the count beside Status reads `999+`, and the status screen has the exact totals. When a search or index failure repeats with no success in between, the screen shows one entry with a count and the last time, and the count adds every repeat. A search process that fails for days can therefore show a large count.
