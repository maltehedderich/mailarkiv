# Search

This page explains how search matches words, addresses, and dates, what it covers, and its limits. Read it when a search finds too much, too little, or nothing.

Search is on the messages page. **Words** matches the subject, sender, recipients, body text, and attachment names. **Filters** opens the rest: From, To, Subject, Attachment name, First day and Last day, and Has attachments. To covers To, Cc, and Bcc. A message must match every word and every filter.

How words match:

- Capital letters are ignored: `quartals` finds "Quartalsbericht" and "QUARTALS".
- Accents are not: `müller` finds "Müller" and "MÜLLER", but not "Muller".
- A word of two or more characters also matches longer words that start with it. A word of one character matches only itself, so `a` doesn't find "apfel".
- Spaces and punctuation separate words. There are no phrases, operators, or wildcards: `OR` is an ordinary word, and quotes and `-` are punctuation. A search with no letters or digits and no filter shows the full list.
- Words over 100 bytes aren't indexed. In mail, they are almost always encoded data.

In From and To:

- A complete address, such as `anna@example.com`, finds exactly that address.
- A domain, such as `example.com` or `@example.com`, finds every address at that domain. It doesn't find `mail.example.com` or `attacker-example.com`.
- Anything else matches as words in that field.

For a [journal report](journal-reports.md) shown as the message inside it, the envelope's addresses count beside the message's own header:

- **To** and **Words** match every envelope recipient, Bcc included, and the list or mailbox an address was expanded or forwarded from.
- **From** and **Words** match the envelope sender and the on-behalf-of address.
- An envelope value that isn't an email address, such as an X.500 name, matches as words.

A report that shows as received has no envelope addresses in From or To. Its envelope is body text, so Words finds it there.

Each message has a list date. It's the date in the Date header, unless that header is missing, can't be read, or is more than 24 hours after MailArkiv first archived the message. Then it's the first archive time, and the row marks it as the archive time. The list and the results are in list date order, newest first. The date range includes its first and last day, in the browser's time zone. Has attachments ignores embedded images such as signature logos.

What search covers:

- **Covered:** subject, sender, recipients, the first 2,000,000 bytes of each text and HTML body, and attachment names.
- **Not covered:** attachment contents and the contents of attached messages. The one exception is the message in a [journal report](journal-reports.md) that MailArkiv shows in the report's place. Messages that Couldn't be read match nothing; **Processing problems** lists them.

## Limits

- Results come 50 to a page, up to page 2,000, which is the first 100,000 results. The total still counts every match. Add words or filters to reach later ones.
- A search stops after 10 seconds, and the page says "This search took too long. Add words or filters."
- Results say how many messages they can't include yet: those not processed yet, waiting to be indexed, or not yet reached by a build.
- When nothing else waits, a new message is searchable within 60 seconds.

Search words and filters travel in request bodies, never in a page or request address, so reverse proxy logs and browser history don't record them. The log and the status screen don't contain them either. The browser keeps the last search and its results in the tab's session storage until the tab closes, so Back from a message shows them again.
