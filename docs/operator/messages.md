# Messages, the preview, and attachments

This page explains what you see when you open a message: the preview, the attachments, and the original. Read it to find out why links and images in a preview don't load, or how to save an attachment or the exact original.

Opening a message shows its sender, recipients, date, state and problems, attachments, and body, with links to download the original and open its history. The HTML body shows in a preview. When the message also has a text body, you can switch to it. Plain text shows as text, and links in it can't be clicked.

The preview is a sandboxed frame with a Content Security Policy that blocks scripts and requests to the internet:

- No script or plugin runs, no form submits, and no window or dialog opens. The preview can't navigate MailArkiv, change the page around it, or read the session or any other MailArkiv data.
- Nothing loads from the internet: no images, style sheets, fonts, frames, or prefetch hints. Opening the preview's own address, `/api/messages/<id>/html`, in a tab gives the same isolation.
- Links don't open, because opening one would load a page from the internet inside the preview. MailArkiv removes their targets. To follow a link, copy its address from the plain text, which shows addresses as text. When the message has no plain text, or its plain text doesn't show the address, download the original and open it in a mail app.
- Embedded images in PNG, JPEG, GIF, and WebP show in place, up to 10,000,000 decoded bytes per message. The preview says when some were left out for the limit. Other formats, such as SVG and TIFF, and damaged images don't show. Every embedded image is listed as an attachment either way.
- Styles written inside the message apply in the light color scheme. The preview always sits on a white surface, so MailArkiv rewrites `prefers-color-scheme` rules and `color-scheme` declarations in the message as light. Mail with its own dark-mode styles keeps its light-theme colors in both themes.

While the HTML shows, **Why don't links open?** beside the HTML and Plain text switch opens that reason and how to follow a link. When the HTML refers to images on the internet, a band above the preview says they aren't loaded, with **Why?** after that, which opens the reason, and **Load images** at its end. The choice to load images covers only that view of that message and isn't remembered. After loading:

- Only images load, always over HTTPS, and without the preview's address in a `Referer` header.
- Loading can tell the sender, or a tracking service, when and from which network address the message was opened. For phishing and spam, it confirms that someone reads the mailbox. Open other people's mail with that in mind.
- The images weren't archived. They show as they are now, not as they arrived, and may have changed or be gone.

The offer comes from scanning `img`, `srcset`, `background`, and CSS `url(` references. A reference the scan misses still can't load, but the message may then show no offer.

Each attachment shows its name, type, size, and whether its encoding is damaged. **Save** always downloads the decoded bytes. The browser never displays an attachment, even when someone opens its address directly. The saved name drops control characters, bidirectional characters, `/`, and `\`. It's `attachment-<position>` when the part has no name, and an attached message gets `.eml`. A damaged attachment saves the bytes that could be decoded. MailArkiv doesn't read attachment contents.

For a [journal report](journal-reports.md) shown as the message inside it, the original to download is the report, byte for byte as it was archived. The page says so, and shows the report's envelope below the message's own From, To, Cc, and Bcc:

| Fact                | What it is                                                                                                                                                                                                                                     |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Envelope sender     | The report's `Sender` line, or "(no sender)" when it's empty, as for a system message                                                                                                                                                          |
| On behalf of        | The report's `On-Behalf-Of` line, when it has an address                                                                                                                                                                                       |
| Envelope recipients | Every address the message was delivered to, each as To, Cc, Bcc, or Type unknown when the mail server couldn't tell. "expanded from" names the distribution list the sender wrote, and "forwarded from" the mailbox that forwarded the message |

The envelope sender isn't necessarily the SMTP sender. The mail server fills it in, and a real AWS WorkMail report gave the address in the From header there, not the one in Return-Path. Values show as the report gives them, without angle brackets.
