package collect

import (
	"context"
	"slices"
	"testing"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
)

// listing answers LIST with names under one delimiter, none of them marked.
func listing(delim rune, names ...string) []*imap.ListData {
	listed := make([]*imap.ListData, len(names))
	for i, name := range names {
		listed[i] = &imap.ListData{Mailbox: name, Delim: delim}
	}
	return listed
}

// mark gives a listed folder a special use.
func mark(t *testing.T, listed []*imap.ListData, name string, use imap.MailboxAttr) {
	t.Helper()
	i := slices.IndexFunc(listed, func(data *imap.ListData) bool { return data.Mailbox == name })
	if i < 0 {
		t.Fatalf("%q isn't listed", name)
	}
	listed[i].Attrs = append(listed[i].Attrs, use)
}

func assertSpecialUse(t *testing.T, listed []*imap.ListData, use imap.MailboxAttr, names, want []string) {
	t.Helper()
	is := specialUse(listed, use, names)
	var got []string
	for _, data := range listed {
		if is(data) {
			got = append(got, data.Mailbox)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", use, got, want)
	}
}

// The server's marks decide, whatever a folder is called. Names count only for
// the use that it marks no folder for.
func TestSpecialUseMarks(t *testing.T) {
	for name, test := range map[string]struct {
		folders     []string
		markedTrash []string
		markedSpam  []string
		trash, spam []string
	}{
		"both marked, under names that say nothing": {
			folders:     []string{"INBOX", "Altpapier", "Werbung", "Archiv"},
			markedTrash: []string{"Altpapier"}, markedSpam: []string{"Werbung"},
			trash: []string{"Altpapier"}, spam: []string{"Werbung"},
		},
		"a known name beside the marked folder": {
			folders:     []string{"INBOX", "Papierkorb", "Trash", "Junk", "Spam"},
			markedTrash: []string{"Papierkorb"}, markedSpam: []string{"Spam"},
			trash: []string{"Papierkorb"}, spam: []string{"Spam"},
		},
		"only Trash marked": {
			folders:     []string{"INBOX", "Altpapier", "Trash", "Spamverdacht"},
			markedTrash: []string{"Altpapier"},
			trash:       []string{"Altpapier"}, spam: []string{"Spamverdacht"},
		},
		"only Spam marked": {
			folders:    []string{"INBOX", "Werbung", "Junk", "Papierkorb"},
			markedSpam: []string{"Werbung"},
			trash:      []string{"Papierkorb"}, spam: []string{"Werbung"},
		},
		"several marked for one use": {
			folders:     []string{"INBOX", "Alt", "Älter", "Junk"},
			markedTrash: []string{"Alt", "Älter"},
			trash:       []string{"Alt", "Älter"}, spam: []string{"Junk"},
		},
		"below a marked folder": {
			folders:     []string{"INBOX", "Alt", "Alt/2024", "Alt/2024/Mai", "Alt 2024", "Altona"},
			markedTrash: []string{"Alt"},
			trash:       []string{"Alt", "Alt/2024", "Alt/2024/Mai"},
		},
		// Every folder is below INBOX here, so its mark would leave out all mail.
		"INBOX marked": {
			folders:     []string{"INBOX", "INBOX/Archiv", "INBOX/Trash"},
			markedTrash: []string{"INBOX"}, markedSpam: []string{"INBOX"},
			trash: []string{"INBOX/Trash"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			listed := listing('/', test.folders...)
			for _, folder := range test.markedTrash {
				mark(t, listed, folder, imap.MailboxAttrTrash)
			}
			for _, folder := range test.markedSpam {
				mark(t, listed, folder, imap.MailboxAttrJunk)
			}
			assertSpecialUse(t, listed, imap.MailboxAttrTrash, trashNames, test.trash)
			assertSpecialUse(t, listed, imap.MailboxAttrJunk, spamNames, test.spam)
		})
	}
}

// Without marks, a folder is known by its own name or that of a folder above
// it, never by a part of a name.
func TestSpecialUseNames(t *testing.T) {
	for name, test := range map[string]struct {
		delim       rune
		folders     []string
		trash, spam []string
	}{
		"Dovecot":        {'/', []string{"INBOX", "Drafts", "Junk", "Sent", "Trash"}, []string{"Trash"}, []string{"Junk"}},
		"GMX":            {'/', []string{"INBOX", "Entwürfe", "Gelöscht", "Gesendet", "Spamverdacht"}, []string{"Gelöscht"}, []string{"Spamverdacht"}},
		"WEB.DE":         {'/', []string{"INBOX", "Papierkorb", "Spamverdacht"}, []string{"Papierkorb"}, []string{"Spamverdacht"}},
		"Apple Mail":     {'/', []string{"INBOX", "Deleted Messages", "Junk"}, []string{"Deleted Messages"}, []string{"Junk"}},
		"English":        {'/', []string{"INBOX", "Deleted Items", "Junk E-mail", "Junk Email"}, []string{"Deleted Items"}, []string{"Junk E-mail", "Junk Email"}},
		"German":         {'/', []string{"INBOX", "Gelöschte Elemente", "Gelöschte Objekte", "Junk-E-Mail"}, []string{"Gelöschte Elemente", "Gelöschte Objekte"}, []string{"Junk-E-Mail"}},
		"French":         {'/', []string{"INBOX", "Corbeille", "Éléments supprimés", "Courrier indésirable"}, []string{"Corbeille", "Éléments supprimés"}, []string{"Courrier indésirable"}},
		"Spanish":        {'/', []string{"INBOX", "Papelera", "Elementos eliminados", "Correo no deseado"}, []string{"Papelera", "Elementos eliminados"}, []string{"Correo no deseado"}},
		"Italian":        {'/', []string{"INBOX", "Cestino", "Posta eliminata", "Posta indesiderata"}, []string{"Cestino", "Posta eliminata"}, []string{"Posta indesiderata"}},
		"Dutch":          {'/', []string{"INBOX", "Prullenbak", "Verwijderde items", "Ongewenste e-mail"}, []string{"Prullenbak", "Verwijderde items"}, []string{"Ongewenste e-mail"}},
		"case":           {'/', []string{"inbox", "TRASH", "GELÖSCHTE ELEMENTE", "junk e-mail"}, []string{"TRASH", "GELÖSCHTE ELEMENTE"}, []string{"junk e-mail"}},
		"below INBOX":    {'.', []string{"INBOX", "INBOX.Archiv", "INBOX.Trash", "INBOX.Trash.2024", "INBOX.Spam"}, []string{"INBOX.Trash", "INBOX.Trash.2024"}, []string{"INBOX.Spam"}},
		"parent missing": {'/', []string{"INBOX", "Trash/2024", "Spam/2024/Mai"}, []string{"Trash/2024"}, []string{"Spam/2024/Mai"}},
		// The slash is part of these names, because it isn't the delimiter.
		"another delimiter": {'.', []string{"INBOX", "Trash/2024", "Projekte/Spam"}, nil, nil},
		"no hierarchy":      {0, []string{"INBOX", "Trash", "Trash/2024", "Spam"}, []string{"Trash"}, []string{"Spam"}},
		"mail to keep":      {'/', []string{"INBOX", "Archiv", "Papierkorb 2024", "Trashcans Ltd", "Spamfilter", "Deleted", "Bulk Mail", "Sent"}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			listed := listing(test.delim, test.folders...)
			assertSpecialUse(t, listed, imap.MailboxAttrTrash, trashNames, test.trash)
			assertSpecialUse(t, listed, imap.MailboxAttrJunk, spamNames, test.spam)
		})
	}
}

// A check asks for the marks wherever the server can be asked, and takes those
// it gets unasked.
func TestCheckFindsTrashAndSpam(t *testing.T) {
	check := func(t *testing.T, options imaptest.Options, prepare func(*imaptest.Server)) []ServerFolder {
		t.Helper()
		options.Security, options.User, options.Password = imaptest.ImplicitTLS, testUser, testPassword
		double, err := imaptest.New(options)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { double.Close() })
		prepare(double)
		folders, err := newFixture(t, double).start(t).Check(context.Background(), checkInputFor(t, double, "tls"))
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		return folders
	}
	want := []ServerFolder{
		{Name: "INBOX", Messages: count(0)},
		{Name: "Altpapier", Messages: count(0), Trash: true},
		{Name: "Altpapier/2024", Messages: count(0), Trash: true},
		{Name: "Werbung", Messages: count(0), Spam: true},
	}

	for name, options := range map[string]imaptest.Options{
		"with LIST-STATUS":    {SpecialUse: true, ListStatus: true},
		"without LIST-STATUS": {SpecialUse: true},
	} {
		t.Run("asked "+name, func(t *testing.T) {
			assertFolders(t, check(t, options, func(double *imaptest.Server) {
				addFolders(t, double, "Altpapier", "Altpapier/2024", "Werbung")
				double.SetSpecialUse("Altpapier", imap.MailboxAttrTrash)
				double.SetSpecialUse("Werbung", imap.MailboxAttrJunk)
			}), want)
		})
	}

	// A server may mark folders in a plain LIST, and no capability says that it
	// does (RFC 6154, section 2).
	t.Run("unasked", func(t *testing.T) {
		assertFolders(t, check(t, imaptest.Options{}, func(double *imaptest.Server) {
			double.AddListEntry("Altpapier", imap.MailboxAttrTrash)
			double.AddListEntry("Werbung", imap.MailboxAttrJunk)
		}), []ServerFolder{
			{Name: "INBOX", Messages: count(0)}, {Name: "Altpapier", Trash: true}, {Name: "Werbung", Spam: true},
		})
	})

	t.Run("a Trash that can't be opened", func(t *testing.T) {
		assertFolders(t, check(t, imaptest.Options{}, func(double *imaptest.Server) {
			addFolders(t, double, "Altpapier/2024")
			double.AddListEntry("Altpapier", imap.MailboxAttrTrash, imap.MailboxAttrNoSelect)
		}), []ServerFolder{
			{Name: "INBOX", Messages: count(0)}, {Name: "Altpapier/2024", Messages: count(0), Trash: true},
		})
	})
}
