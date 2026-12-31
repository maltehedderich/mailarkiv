package collect

import (
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// The names of Trash and Spam on servers that don't mark them, compared
// without regard to case. A wrong match leaves a folder out of the archive,
// which is easy to miss, so list a name only if a server or mail program
// creates it and people have no other use for it.
var (
	trashNames = []string{
		"Trash",            // Dovecot and Thunderbird
		"Deleted Items",    // Exchange and Outlook
		"Deleted Messages", // iCloud and Apple Mail
		"Papierkorb",       // WEB.DE and GMX
		"Gelöscht",         // GMX, where nobody can rename it
		"Corbeille",        // French
		"Papelera",         // Spanish
		"Cestino",          // Italian
		"Prullenbak",       // Dutch
		// "Deleted Items" in other languages. Up to Outlook 2007, the German
		// one was "Gelöschte Objekte".
		"Gelöschte Elemente",
		"Gelöschte Objekte",
		"Éléments supprimés",
		"Elementos eliminados",
		"Posta eliminata",
		"Verwijderde items",
	}
	spamNames = []string{
		"Junk",         // Dovecot, Apple Mail, and Thunderbird
		"Spam",         // Gmail and many other providers
		"Spamverdacht", // WEB.DE and GMX
		"Junk E-mail",  // Exchange and Outlook
		"Junk Email",   // Exchange and Outlook, in newer versions
		// "Junk Email" in other languages.
		"Junk-E-Mail",
		"Courrier indésirable",
		"Correo no deseado",
		"Posta indesiderata",
		"Ongewenste e-mail",
	}
)

type folderUse struct{ trash, spam, shared bool }

// folderUses returns what each listed folder is for, by name. A folder that
// can't be opened still says what the ones below it are. The mailbox's own
// folders and the shared ones are judged apart: a server that marks the
// mailbox's own Trash may leave another person's without a mark, or the other
// way round.
func folderUses(listed []*imap.ListData, isShared func(*imap.ListData) bool) map[string]folderUse {
	groups := map[bool][]*imap.ListData{}
	for _, data := range listed {
		shared := isShared(data)
		groups[shared] = append(groups[shared], data)
	}
	uses := map[string]folderUse{}
	for shared, group := range groups {
		isTrash := specialUse(group, imap.MailboxAttrTrash, trashNames)
		isSpam := specialUse(group, imap.MailboxAttrJunk, spamNames)
		for _, data := range group {
			uses[data.Mailbox] = folderUse{trash: isTrash(data), spam: isSpam(data), shared: shared}
		}
	}
	return uses
}

// specialUse returns whether a listed folder has a special use or lies below
// one that has. The server's marks decide. Only if it marks no folder for this
// use do names count. INBOX is never one, because a server can put every other
// folder below it.
func specialUse(listed []*imap.ListData, use imap.MailboxAttr, names []string) func(*imap.ListData) bool {
	var marked []string
	for _, data := range listed {
		if slices.Contains(data.Attrs, use) && !isInbox(data.Mailbox) {
			marked = append(marked, data.Mailbox)
		}
	}
	if len(marked) > 0 {
		return func(data *imap.ListData) bool {
			return slices.ContainsFunc(marked, func(name string) bool { return isOrIsBelow(data, name) })
		}
	}
	return func(data *imap.ListData) bool {
		return slices.ContainsFunc(segments(data), func(segment string) bool {
			return slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(segment, name) })
		})
	}
}

func isOrIsBelow(data *imap.ListData, name string) bool {
	rest, found := strings.CutPrefix(data.Mailbox, name)
	return found && (rest == "" || data.Delim != 0 && strings.HasPrefix(rest, string(data.Delim)))
}

// segments splits a folder's name at the server's delimiter, which is 0 where
// folders have no hierarchy.
func segments(data *imap.ListData) []string {
	if data.Delim == 0 {
		return []string{data.Mailbox}
	}
	return strings.Split(data.Mailbox, string(data.Delim))
}

// isInbox reports whether name is INBOX, the only folder name that ignores
// case.
func isInbox(name string) bool { return strings.EqualFold(name, "INBOX") }
