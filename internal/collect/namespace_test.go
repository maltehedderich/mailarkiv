package collect

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
)

// A folder is shared if its longest prefix is a shared one.
func TestSharedFolders(t *testing.T) {
	for name, test := range map[string]struct {
		spaces  namespaces
		delim   rune
		folders []string
		want    []string
	}{
		"own only": {
			namespaces{own: []string{""}}, '/',
			[]string{"INBOX", "Archiv", "shared/ben/INBOX"}, nil,
		},
		"Dovecot": {
			namespaces{own: []string{""}, shared: []string{"shared/", "Public/"}}, '/',
			[]string{"INBOX", "Archiv", "Public relations", "Public/Announcements", "sharedish", "shared", "shared/ben/INBOX"},
			[]string{"Public/Announcements", "shared", "shared/ben/INBOX"},
		},
		// The shared folders have an empty prefix, and the mailbox's own don't.
		"Cyrus": {
			namespaces{own: []string{"INBOX."}, shared: []string{"user.", ""}}, '.',
			[]string{"INBOX", "INBOX.Archiv", "INBOX.user.x", "Announcements", "user.ben", "user.ben.Trash"},
			[]string{"Announcements", "user.ben", "user.ben.Trash"},
		},
		"a prefix without the delimiter": {
			namespaces{own: []string{""}, shared: []string{"~"}}, '/',
			[]string{"INBOX", "Mail", "~ben/Mail"}, []string{"~ben/Mail"},
		},
		"shared below INBOX": {
			namespaces{own: []string{"INBOX."}, shared: []string{"INBOX.shared."}}, '.',
			[]string{"INBOX", "INBOX.Archiv", "INBOX.shared.ben"}, []string{"INBOX.shared.ben"},
		},
		"own below shared": {
			namespaces{own: []string{"Users/anna/"}, shared: []string{"Users/"}}, '/',
			[]string{"INBOX", "Users/anna/Archiv", "Users/ben/Archiv"}, []string{"Users/ben/Archiv"},
		},
		"no hierarchy": {
			namespaces{own: []string{""}, shared: []string{"shared/"}}, 0,
			[]string{"INBOX", "shared/ben"}, []string{"shared/ben"},
		},

		// None of these may take the mailbox's own folders.
		"nothing": {namespaces{}, '/', []string{"INBOX", "Archiv"}, nil},
		"an empty shared prefix alone": {
			namespaces{shared: []string{""}}, '/', []string{"INBOX", "Archiv"}, nil,
		},
		"an empty shared prefix beside an empty own one": {
			namespaces{own: []string{""}, shared: []string{"", ""}}, '/', []string{"INBOX", "Archiv"}, nil,
		},
		"INBOX shared": {
			namespaces{own: []string{""}, shared: []string{"INBOX", "INBOX/"}}, '/',
			[]string{"INBOX", "INBOX/Archiv", "Archiv"}, nil,
		},
		"INBOX shared, in another case": {
			namespaces{own: []string{""}, shared: []string{"Inbox/"}}, '/',
			[]string{"Inbox", "Inbox/Archiv", "Archiv"}, nil,
		},
		"an own prefix that isn't INBOX": {
			namespaces{own: []string{"mail/"}, shared: []string{""}}, '/',
			[]string{"INBOX", "INBOX/Archiv", "mail/Archiv"}, nil,
		},
		"every folder shared": {
			namespaces{shared: []string{"user/", "Public/"}}, '/', []string{"Public/A", "user/ben"}, nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			listed := listing(test.delim, test.folders...)
			isShared := test.spaces.among(listed)
			var got []string
			for _, data := range listed {
				if isShared(data) {
					got = append(got, data.Mailbox)
				}
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("shared = %q, want %q", got, test.want)
			}
		})
	}
}

// The mailbox's own Trash and another person's are found apart, so a mark on
// one doesn't hide the other.
func TestFolderUsesApart(t *testing.T) {
	folders := []string{"INBOX", "Trash", "Archiv", "shared/ben/INBOX", "shared/ben/Trash"}
	spaces := namespaces{own: []string{""}, shared: []string{"shared/"}}
	for name, marked := range map[string]string{
		"no marks": "", "own marked": "Trash", "another person's marked": "shared/ben/Trash",
	} {
		t.Run(name, func(t *testing.T) {
			listed := listing('/', folders...)
			if marked != "" {
				mark(t, listed, marked, imap.MailboxAttrTrash)
			}
			uses := folderUses(listed, spaces.among(listed))
			for folder, want := range map[string]folderUse{
				"INBOX": {}, "Archiv": {}, "Trash": {trash: true},
				"shared/ben/INBOX": {shared: true}, "shared/ben/Trash": {trash: true, shared: true},
			} {
				if uses[folder] != want {
					t.Errorf("%s = %+v, want %+v", folder, uses[folder], want)
				}
			}
		})
	}
}

// checkShared checks a mailbox with Ben's INBOX and a team folder in it, and
// wants the whole list, with shared set on the folders in want alone.
func checkShared(t *testing.T, cfg config, options imaptest.Options, hook imaptest.Hook, want ...string) *imaptest.Server {
	t.Helper()
	options.User, options.Password = testUser, testPassword
	double, err := imaptest.New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { double.Close() })
	addFolders(t, double, "Archiv", "shared/ben/INBOX", "team/Plan")
	double.SetHook(hook)
	security := map[imaptest.Security]string{imaptest.ImplicitTLS: "tls", imaptest.StartTLS: "starttls"}[options.Security]
	folders, err := newFixture(t, double).startWith(t, cfg).Check(context.Background(), checkInputFor(t, double, security))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	list := []ServerFolder{}
	for _, name := range []string{"INBOX", "Archiv", "shared/ben/INBOX", "team/Plan"} {
		list = append(list, ServerFolder{Name: name, Messages: count(0), Shared: slices.Contains(want, name)})
	}
	assertFolders(t, folders, list)
	return double
}

func TestCheckFindsSharedFolders(t *testing.T) {
	const answer = `(("" "/")) (("shared/" "/")) (("team/" "/"))`
	for name, options := range map[string]imaptest.Options{
		"over TLS":         {Security: imaptest.ImplicitTLS},
		"over STARTTLS":    {Security: imaptest.StartTLS},
		"with LIST-STATUS": {Security: imaptest.ImplicitTLS, ListStatus: true},
	} {
		t.Run(name, func(t *testing.T) {
			options.Namespaces = answer
			checkShared(t, productionConfig(), options, nil, "shared/ben/INBOX", "team/Plan")
		})
	}

	for name, test := range map[string]struct {
		answer string
		shared []string
	}{
		// The standard puts no space between them.
		"two of one kind":              {`(("" "/")) NIL (("shared/" "/")("team/" "/"))`, []string{"shared/ben/INBOX", "team/Plan"}},
		"NIL":                          {`NIL NIL NIL`, nil},
		"an answer go-imap can't read": {`(("" "/")) (("shared/" "/"))`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			checkShared(t, productionConfig(), imaptest.Options{Security: imaptest.ImplicitTLS, Namespaces: test.answer}, nil, test.shared...)
		})
	}

	t.Run("without NAMESPACE", func(t *testing.T) {
		double := checkShared(t, productionConfig(), imaptest.Options{Security: imaptest.ImplicitTLS}, nil)
		if slices.ContainsFunc(double.Commands(), func(c imaptest.Command) bool { return c.Name == "NAMESPACE" }) {
			t.Error("the check sent NAMESPACE to a server that doesn't offer it")
		}
	})

	// The list is complete by then, so none of these fails the check.
	for name, failure := range map[string]error{
		"NO": imaptest.No("", "Not today"), "BAD": imaptest.Bad("", "Unknown command"), "a hang-up": imaptest.ErrHangUp,
	} {
		t.Run(name, func(t *testing.T) {
			options := imaptest.Options{Security: imaptest.ImplicitTLS, Namespaces: answer}
			checkShared(t, productionConfig(), options, failNamespace(failure))
		})
	}

	t.Run("no answer", func(t *testing.T) {
		cfg := productionConfig()
		cfg.optional = 200 * time.Millisecond
		started := time.Now()
		checkShared(t, cfg, imaptest.Options{Security: imaptest.ImplicitTLS, Namespaces: answer}, failNamespace(imaptest.ErrStall))
		if took := time.Since(started); took >= cfg.idle {
			t.Errorf("the check took %v, want less than the idle limit of %v", took, cfg.idle)
		}
	})
}

func failNamespace(err error) imaptest.Hook {
	return func(command imaptest.Command) error {
		if command.Name == "NAMESPACE" {
			return err
		}
		return nil
	}
}

// go-imap decodes the names in LIST, but not the prefixes in NAMESPACE.
func TestCheckFindsSharedFoldersWithOtherLetters(t *testing.T) {
	for name, test := range map[string]struct{ answer, folder string }{
		"umlaut":    {`(("" "/")) NIL (("&ANY-ffentliche Ordner/" "/"))`, "Öffentliche Ordner/Plan"},
		"ampersand": {`(("" "/")) NIL (("Haus &- Hof/" "/"))`, "Haus & Hof/Plan"},
	} {
		t.Run(name, func(t *testing.T) {
			double, err := imaptest.New(imaptest.Options{
				Security: imaptest.ImplicitTLS, User: testUser, Password: testPassword, Namespaces: test.answer,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { double.Close() })
			addFolders(t, double, "Archiv", test.folder)
			folders, err := newFixture(t, double).start(t).Check(context.Background(), checkInputFor(t, double, "tls"))
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			assertFolders(t, folders, []ServerFolder{
				{Name: "INBOX", Messages: count(0)}, {Name: "Archiv", Messages: count(0)},
				{Name: test.folder, Messages: count(0), Shared: true},
			})
		})
	}
}

func TestDecodeFolderName(t *testing.T) {
	for encoded, want := range map[string]string{
		"":                            "",
		"shared/":                     "shared/",
		"&ANY-ffentliche Ordner/":     "Öffentliche Ordner/",
		"Haus &- Hof/":                "Haus & Hof/",
		"&-ANY-/":                     "&ANY-/",
		"~peter/&U,BTFw-/&ZeVnLIqe-/": "~peter/台北/日本語/",
		"&2DTdHg-/":                   "𝄞/",
		"Öffentliche Ordner/":         "Öffentliche Ordner/",
		"Haus & Hof/":                 "Haus & Hof/",
		"R&D/":                        "R&D/",
		"not base64 &A?-/":            "not base64 &A?-/",
		"half a character &AN-/":      "half a character &AN-/",
		"no end &ANY/":                "no end &ANY/",
	} {
		if got := decodeFolderName(encoded); got != want {
			t.Errorf("decodeFolderName(%q) = %q, want %q", encoded, got, want)
		}
	}
}

// If go-imap decodes the prefixes itself one day, a decoded one that looks
// encoded still finds its folders.
func TestDecodedPrefixesStay(t *testing.T) {
	for _, prefix := range []string{"Öffentliche Ordner/", "R&D/", "R&-D/", "&ANY-/"} {
		spaces := namespaces{own: []string{""}, shared: prefixesOf([]imap.NamespaceDescriptor{{Prefix: prefix, Delim: '/'}})}
		listed := listing('/', "INBOX", prefix+"Plan")
		isShared := spaces.among(listed)
		if isShared(listed[0]) || !isShared(listed[1]) {
			t.Errorf("%q: INBOX shared = %t, %s shared = %t, want only the second", prefix,
				isShared(listed[0]), listed[1].Mailbox, isShared(listed[1]))
		}
	}
}
