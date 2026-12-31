# Collect Gmail and Google Workspace mailboxes

MailArkiv can collect a Gmail or Google Workspace mailbox after its owner has signed in at Google once, without an app password. This page covers the OAuth client that you create at Google first, how to add a mailbox, and what to do when a mailbox shows **Needs attention** or Google shows an error.

Releases up to 2026.12.10 don't have this. With those, collect the mailbox over IMAP [with an app password](bring-mail-in.md#google), which goes on working in newer ones too.

The menu names and limits on this page are from Google's own documentation of December 2026. The sign-in, the syncs, access that the owner removed, and **Connect again** have been tested with one Google Workspace mailbox and the audience **Internal**. **External**, Gmail accounts outside Google Workspace, and the other errors below have been tested only with a stand-in for Google. If Google behaves differently, [tell us](troubleshooting.md#ask-a-question-or-report-a-bug).

## What you need

- **The key:** collection works only while the server runs with [the key](key.md). It encrypts the client's secret and the access to each mailbox.
- **An address that Google accepts:** you must have MailArkiv open at `https://` with a public domain name. `http://localhost` is enough only if all mailboxes are in your own Google Workspace organization, because Google doesn't let you [publish an app](#create-the-client-at-google) that uses it. Google refuses plain HTTP elsewhere, IP addresses other than `127.0.0.1`, and names that aren't public, such as `archive.internal`. See [Set up HTTPS](https.md). For `localhost` on another machine, forward the port over SSH with `ssh -L 8080:127.0.0.1:8080 you@server`, and open `http://localhost:8080`. The address matters only while someone signs in at Google, not for the syncs.
- **A Google account** that can create a project in the [Google Cloud console](https://console.cloud.google.com/). For Google Workspace, use an account of your organization.
- **The mailbox's owner,** who signs in at Google in the browser that you use for MailArkiv. The sign-in can't be sent as a link. For an owner in another place, an [app password](bring-mail-in.md#google) that they create may be easier.
- **Connections from the server** to `oauth2.googleapis.com` on port 443 and to `imap.gmail.com` on port 993.

## Create the client at Google

An OAuth client tells Google which program asks for a mailbox. Yours belongs to you, so no mail and no access passes through anyone else. You need one for the whole installation.

1. **Create a project** in the Google Cloud console, and use it for nothing else.
2. **Name the app:** open **Menu > Google Auth platform > Branding** and press **Get started**. The app name is what the mailbox's owner reads at Google, so call it MailArkiv. The same form asks for a support address and for the audience.
3. **Choose the audience** in that form:

   | Your mailboxes                                | Audience     | What that means                                                                                                                |
   | --------------------------------------------- | ------------ | ------------------------------------------------------------------------------------------------------------------------------ |
   | All in your own Google Workspace organization | **Internal** | Only accounts of your organization can sign in. Google shows no warning. The project must belong to the organization           |
   | Gmail, or in several organizations            | **External** | Any Google account can sign in, up to 100 in total. Google warns each owner that it hasn't verified the app, which is your own |

4. **For External, publish the app:** open **Google Auth platform > Audience** and press **Publish app**, so that the status is **In production**. While it's **Testing**, Google ends each mailbox's access after 7 days, and MailArkiv stops collecting. Google refuses to publish while a client has a redirect URI without HTTPS, and `http://localhost` counts as one. To only try MailArkiv there, leave the status on **Testing** and add the mailbox under **Test users**.
5. **Add the scope:** open **Google Auth platform > Data Access**, press **Add or remove scopes**, add `https://mail.google.com/`, and save. MailArkiv also asks for `openid` and `email`, which only tell it whose account it is. Select those two if the list offers them.
6. **Create the client:** open **Google Auth platform > Clients**, press **Create client**, and choose **Web application**. Under **Authorized redirect URIs**, press **Add URI** and enter the address that MailArkiv shows under **Sources → Add a Google mailbox**. It's MailArkiv's own address with `/sources/google` at the end, such as `https://archive.example.test/sources/google`.
7. **Copy the client ID and the client secret** before you close the window. Google shows the secret only this once.

If you open MailArkiv at more than one address, add a redirect URI for each. Google can take from 5 minutes to a few hours to apply a change.

### In Google Workspace

An administrator of the organization may have to allow the client. Both settings are in the [Admin console](https://admin.google.com/), and a change can take up to 24 hours:

- **IMAP:** under **Apps > Google Workspace > Gmail > End User Access > POP and IMAP access**, IMAP must be on. If only some mail clients are allowed there, add the client ID.
- **Third-party apps:** if your organization restricts them, open **Security > Access and data control > API controls > Manage Third-Party App Access**, add the client ID, and choose **Trusted**.

Gmail accounts outside Google Workspace always have IMAP on.

## Add a mailbox

1. Open **Sources → Add a mailbox** and choose **Google mailbox**. While you have no source yet, press **Add a Google mailbox** instead. The first time, enter the client ID and the client secret, and press **Save client**.
2. Press **Continue to Google**. The mailbox's owner signs in and allows the access, within 15 minutes. If Google warns that it hasn't verified the app, the owner goes on under **Advanced**. MailArkiv never sees the password.
3. Google sends the browser back to MailArkiv, which lists the folders. Nothing is saved yet, and you have another 15 minutes to finish. Reloading the page keeps the sign-in, but not the name and the folders that you chose. Closing the form or signing out ends it.
4. Choose the folders. The one with all mail, **All Mail** in English, is checked. It has everything except Spam and Trash, so it's usually the only one you need. If the form says that Gmail doesn't show it, [turn it on first](#all-mail-is-missing). A message in two folders that you choose is still stored only once.
5. Press **Save**. The first sync starts at once.

It worked when the source's page shows **Waiting** and a time beside **Last successful sync**. From then on, the mailbox behaves like any other one. [What a sync does](imap.md#what-a-sync-does) and [the other problems](imap.md#problems) apply to it too.

### All Mail is missing

Gmail can hide each label from IMAP, also **All Mail**. MailArkiv then checks every other folder except spam and trash, and says "Gmail doesn't show MailArkiv the All Mail folder." That works, with two drawbacks:

- **The first sync takes longer.** A message with several labels is downloaded once for each, and counts toward [the daily limit](#the-daily-limit) every time. It's still stored only once.
- **Mail without a label isn't archived,** because it's in none of the other folders.

To fix it, the owner opens Gmail's settings in a browser, chooses **Labels**, and turns on **Show in IMAP** for **All Mail**. Then press **Sign in again** in the form.

## The daily limit

Google suspends an account that downloads more than [2,500 MB a day](https://knowledge.workspace.google.com/admin/gmail/gmail-bandwidth-limits) over IMAP, typically for 1 hour and at most for 24. The owner can't sign in to Gmail during that time. So MailArkiv downloads at most 2,000 MB from one mailbox in any 24 hours, and leaves the rest for the owner's other mail programs.

A source that reaches this shows **Daily limit reached** and when it goes on, about a day later. You don't have to do anything. A restart, **Resume**, or adding the mailbox again doesn't start a new day.

- **The first sync of a large mailbox takes days:** at least 8 for 15 GB.
- **New mail waits until then,** because MailArkiv starts with the oldest message. Ask the owner to delete nothing before the source shows **Waiting**. MailArkiv never gets a message that is deleted earlier.
- **Other mail programs count too.** If the owner sets up a phone or a computer over IMAP on the same day, press **Pause** meanwhile.

The limit also holds for a mailbox that you added with an app password, at `imap.gmail.com` or `imap.googlemail.com`. Both names lead to the same mailbox, so releases after 2026.12.10 refuse to add it under the second one. If you already have it under both, both sources stay and share the limit.

Releases up to 2026.12.10 have no limit. A mailbox that you added with one of them keeps to it from the first sync after the upgrade, so the rest of a large first sync can then take days. What it downloaded before the upgrade doesn't count. If that was more than 500 MB on the same day, press **Pause**, and press **Resume** a day later.

## What MailArkiv may do in the mailbox

Google's page says that MailArkiv may read, write, and delete all mail, because Google offers nothing narrower for IMAP. MailArkiv opens folders read-only and never changes the mailbox. But anyone who has the key and the data directory, or a backup and the key, could use the access to change it. Keep [the key apart from the backups](key.md).

**Remove** on the source's page deletes MailArkiv's copy of the access. Google goes on listing MailArkiv until the owner removes it there too, among [the account's third-party connections](https://support.google.com/accounts/answer/13533235). An owner who removes it only at Google stops the collection as well: the source then needs attention at its next sync.

## Connect a mailbox again

Google ends the access when the owner changes the Google password, removes MailArkiv at Google, or, in **Testing**, after 7 days. The source then shows **Needs attention** and **Sign-in rejected**, and collects nothing.

Open the source's page and press **Connect again**. The same owner signs in at Google, and the sync goes on where it stopped. MailArkiv refuses another Google account, so a source never mixes two mailboxes. It worked when the source shows **Waiting** and a new time beside **Last successful sync**.

The **Server's reply** on the source's page says why Google refused:

| What you see                                               | What it means                                                                                 | The fix                                                                                                                   |
| ---------------------------------------------------------- | --------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------- |
| `invalid_grant`                                            | The access ended                                                                              | Press **Connect again**. If it comes back every 7 days, [publish the app](#create-the-client-at-google)                   |
| `invalid_client`, `deleted_client`, or `disabled_client`   | Google doesn't know the client, the client or its project is disabled, or the secret is wrong | Press **Change Google client**, see [below](#change-the-client). With the same client ID, the source then syncs by itself |
| `unauthorized_client`                                      | The access was given to another client                                                        | Press **Connect again**                                                                                                   |
| Another code like these, in small letters with underscores | Google no longer accepts the access for another reason                                        | Press **Connect again**                                                                                                   |
| Any other reply, with **Sign-in rejected**                 | The mail server refused the access that Google had just given                                 | For Google Workspace, check that [IMAP is on](#in-google-workspace)                                                       |

## Change the client

Press **Change Google client** under the list in **Sources**. It's there as soon as you have a Google mailbox. Before that, open the form for [a new Google mailbox](#add-a-mailbox) and press **Change client**.

- **A new secret for the same client:** at Google, open the client and press **Add secret**. Enter the new secret in MailArkiv, which doesn't check it. Press **Sync now** on a Google mailbox's page. When that sync has worked, disable the old secret at Google. The mailboxes go on without a new sign-in.
- **Another client ID:** every Google mailbox needs attention from its next sync on, until its owner has [connected it again](#connect-a-mailbox-again). MailArkiv says how many mailboxes that is, and saves the client only after you press **Change client**.

Google deletes a client that wasn't used for 6 months, and mails you 30 days before. A mailbox that syncs keeps it in use.

After you [replace the key](key.md), enter the client again and connect each Google mailbox again.

## When the sign-in doesn't work

After a sign-in that failed, MailArkiv offers **Try again** for a new mailbox. For one that you were connecting again, it offers **Back to the source**, where **Connect again** is.

| What you see                                                          | What it means                                                                                                         | The fix                                                                                                                                                        |
| --------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| "Google won't accept this address." in MailArkiv                      | MailArkiv is open at an address that can't be a redirect URI, so **Continue to Google** and **Connect again** are off | Open it at an [address that Google accepts](#what-you-need). MailArkiv can't tell which names are public, so for `archive.internal` only Google shows an error |
| `redirect_uri_mismatch` at Google                                     | The client doesn't have the address that MailArkiv shows                                                              | Press **Change client** to see the address, then **Keep client**. Compare `https`, the port, and the end. A change at Google can take some hours               |
| `org_internal` at Google                                              | The audience is **Internal**, and the owner isn't in your organization                                                | Sign in with an account of the organization, or choose **External**                                                                                            |
| Google blocks the app or asks for an administrator                    | The organization restricts third-party apps                                                                           | [Trust the client](#in-google-workspace)                                                                                                                       |
| "Google sent you back without access to a mailbox."                   | Someone pressed **Cancel** at Google                                                                                  | Start again, and allow the access                                                                                                                              |
| "The sign-in at Google worked, but gave no access to the mailbox."    | The owner didn't allow the access to Gmail                                                                            | Start again, and allow everything that Google's page lists                                                                                                     |
| "This sign-in at Google is over."                                     | It took over 15 minutes, was used already, or began in another session                                                | Start again. A restart of MailArkiv also ends sign-ins that aren't finished                                                                                    |
| "signed in at Google, but this source collects from another account." | **Connect again** needs the source's own account                                                                      | Start again, and choose that account at Google                                                                                                                 |
| "No Google client is set up, or its secret can't be decrypted"        | No client is saved, or the server runs with another key                                                               | Press **Change Google client** under **Sources**, or **Add a Google mailbox** before the first one                                                             |
