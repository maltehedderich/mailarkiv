// Package archtest enforces module boundaries: who may import whom, and who
// may write to which table. Constitution principle II states the rules, and
// this test keeps them true.
package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/maltehedderich/mailarkiv"

// allowedImports declares each module's dependencies. A module that isn't
// listed fails the check, so a new one needs a decision before it can land.
var allowedImports = map[string][]string{
	"cmd/mailarkiv": {"internal/cli"},
	"internal/cli": {
		"frontend",
		"internal/accesslog",
		"internal/archive",
		"internal/backup",
		"internal/buildinfo",
		"internal/bulkimport",
		"internal/collect",
		"internal/export",
		"internal/fault",
		"internal/identity",
		"internal/intake",
		"internal/oauth",
		"internal/opstatus",
		"internal/passwordkey",
		"internal/processing",
		"internal/search",
		"internal/smtpserver",
		"internal/sqlitedb",
		"internal/web",
	},
	"internal/web": {
		"internal/accesslog",
		"internal/archive",
		"internal/collect",
		"internal/export",
		"internal/identity",
		"internal/intake",
		"internal/opstatus",
		"internal/fault",
		"internal/processing",
		"internal/search",
	},
	"internal/archive": {"internal/opstatus", "internal/sqlitedb", "internal/fault"},
	// Reads archive files and stores their entries through archive's capture.
	// opstatus names the capture failures it maps.
	"internal/bulkimport": {"internal/archive", "internal/opstatus"},
	// Copies the catalog and the originals it references. identity and search
	// clear their own tables in that copy, so each table keeps one writer.
	"internal/backup": {
		"internal/archive",
		"internal/buildinfo",
		"internal/fault",
		"internal/identity",
		"internal/search",
		"internal/sqlitedb",
	},
	"internal/collect": {
		"internal/archive",
		"internal/opstatus",
		"internal/sqlitedb",
		"internal/fault",
		"internal/oauth",
		"internal/passwordkey",
	},
	// Decides who may deliver over SMTP, and stores deliveries through
	// archive's capture.
	"internal/intake": {
		"internal/archive",
		"internal/opstatus",
		"internal/smtpserver",
		"internal/sqlitedb",
	},
	"internal/processing": {"internal/archive", "internal/mailparse", "internal/fault"},
	// The manifest needs history from archive, and labels from collect and
	// intake.
	"internal/export": {
		"internal/archive",
		"internal/buildinfo",
		"internal/collect",
		"internal/identity",
		"internal/intake",
		"internal/fault",
	},
	"internal/search": {
		"internal/archive",
		"internal/processing",
		"internal/opstatus",
		"internal/sqlitedb",
		"internal/fault",
	},
	// These read untrusted bytes, so they import no other module.
	"internal/mailparse":  {},
	"internal/smtpserver": {},
	// Adds the access log's records in the transactions they are about.
	"internal/identity":    {"internal/accesslog", "internal/sqlitedb"},
	"internal/accesslog":   {"internal/sqlitedb"},
	"internal/opstatus":    {},
	"internal/sqlitedb":    {},
	"internal/fault":       {},
	"internal/passwordkey": {},
	"internal/oauth":       {},
	"internal/buildinfo":   {},
	// The IMAP test double. Only tests and the test server under
	// internal/testkit/imaptest/cmd/ may import it.
	"internal/testkit/imaptest":                    {},
	"internal/testkit/imaptest/cmd/imaptestserver": {"internal/testkit/imaptest"},
	// The stand-in for Google's sign-in service, and the program that runs it
	// with a mailbox for the browser tests.
	"internal/testkit/googletest": {"internal/oauth"},
	"internal/testkit/googletest/cmd/googletestserver": {
		"internal/testkit/googletest",
		"internal/testkit/imaptest",
	},
	// The image host double, a standalone program for the browser tests.
	"internal/testkit/imagehost": {},
	// The server with a stand-in identity provider added through the hook, a
	// program for the browser tests. TestOnlyTheirCommandsMayImportTheDoubles
	// keeps every other package from importing it.
	"internal/testkit/providertest": {"internal/cli", "internal/identity", "internal/web"},
	// Checks export files with unzip and bsdtar. Only test files import it.
	"internal/testkit/exporttest": {},
	// Shared Go test helpers. Only test files import it.
	"internal/testkit/testutil": {"internal/sqlitedb"},
	// It writes the license texts of a release, and nothing imports it.
	"internal/licenses": {},
	// The sizing tool, which nothing imports. It signs in through identity,
	// because a rebuild names the account that started it.
	"internal/sizing/cmd/sizing": {
		"internal/archive",
		"internal/backup",
		"internal/identity",
		"internal/processing",
		"internal/search",
		"internal/opstatus",
		"internal/sqlitedb",
	},
}

// Each table has one owning module; only that module may write to it. The shared
// test helpers are exempt, because they seed rows and nothing that ships may
// import them.
var tableOwners = map[string]string{
	"access_log_state":        "internal/accesslog",
	"access_record":           "internal/accesslog",
	"access_record_message":   "internal/accesslog",
	"account":                 "internal/identity",
	"account_link":            "internal/identity",
	"session":                 "internal/identity",
	"sign_in_failure":         "internal/identity",
	"sign_in_block":           "internal/identity",
	"message":                 "internal/archive",
	"source_observation":      "internal/archive",
	"collected_message_count": "internal/archive",
	"imap_source":             "internal/collect",
	"imap_folder":             "internal/collect",
	"imap_message_problem":    "internal/collect",
	"imap_download":           "internal/collect",
	"oauth_client":            "internal/collect",
	"message_summary":         "internal/archive",
	"message_problem":         "internal/archive",
	"imap_journal_source":     "internal/archive",
	"smtp_source":             "internal/intake",
	"smtp_source_network":     "internal/intake",
	"smtp_journal_source":     "internal/archive",
	"smtp_source_delivery":    "internal/archive",
	"reread":                  "internal/archive",
	"index_update":            "internal/archive",
	"processing_counter":      "internal/archive",
	"problem_operation":       "internal/archive",
	"problem_item":            "internal/archive",
	"search_generation":       "internal/search",
	"search_rebuild":          "internal/search",
	"search_needs_rebuild":    "internal/search",
}

// tableWrite finds the table a SQL write names. It ignores case, so a stray
// "update message" in plain text fails loudly and gets reworded, instead of
// lowercase SQL passing unnoticed. A word after the verb that isn't a table,
// such as the SET in DO UPDATE SET, is ignored below.
var tableWrite = regexp.MustCompile(
	`(?i)\b(?:INSERT(?:\s+OR\s+\w+)?\s+INTO|REPLACE\s+INTO|UPDATE(?:\s+OR\s+\w+)?|DELETE\s+FROM)` +
		`\s+(?:\w+\.)?["` + "`" + `\[]?(\w+)`)

// checkFile returns one line per broken rule in a parsed file of module.
func checkFile(module string, file *ast.File) []string {
	var problems []string

	allowed, known := allowedImports[module]
	if !known {
		problems = append(problems, fmt.Sprintf("%s has no import rule", module))
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s has an unreadable import %s", module, spec.Path.Value))
			continue
		}
		target, inRepository := strings.CutPrefix(path, modulePath+"/")
		if inRepository && !slices.Contains(allowed, target) {
			problems = append(problems, fmt.Sprintf("%s imports %s", module, target))
		}
	}

	ast.Inspect(file, func(node ast.Node) bool {
		if sel, ok := node.(*ast.SelectorExpr); ok && sel.Sel.Name == "SeedTestAccount" {
			problems = append(problems, fmt.Sprintf("%s calls SeedTestAccount, which is only for tests", module))
			return true
		}
		literal, isLiteral := node.(*ast.BasicLit)
		if !isLiteral || literal.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(literal.Value)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s has an unreadable string %s", module, literal.Value))
			return true
		}
		for _, match := range tableWrite.FindAllStringSubmatch(text, -1) {
			table := strings.ToLower(match[1])
			if owner, owned := tableOwners[table]; owned && owner != module && module != "internal/testkit/testutil" {
				problems = append(problems, fmt.Sprintf("%s writes to %s, which %s owns", module, table, owner))
			}
		}
		return true
	})

	return problems
}

// TestModuleRules checks the real tree. go/parser ignores build tags, so the
// files behind -tags faults are checked too.
func TestModuleRules(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	visited := map[string]bool{}

	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			relative, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			module := filepath.ToSlash(relative)
			visited[module] = true

			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, problem := range checkFile(module, file) {
				t.Errorf("%s: %s", path, problem)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// A walk from the wrong directory would find nothing and pass, and a
	// removed module would leave a dead rule behind.
	for module := range allowedImports {
		if !visited[module] {
			t.Errorf("the walk didn't reach %s, only %v", module, visited)
		}
	}
}

func parseSource(t *testing.T, source string) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "source.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %q: %v", source, err)
	}
	return file
}

func importing(path string) string {
	return fmt.Sprintf("package x\nimport _ %q\n", modulePath+"/"+path)
}

func usingSQL(sql string) string {
	return fmt.Sprintf("package x\nconst query = %s\n", "`"+sql+"`")
}

// TestCheckerEnforcesAllowedImports checks both halves of checkFile against
// allowedImports: every declared import passes, and every undeclared
// repository import fails.
func TestCheckerEnforcesAllowedImports(t *testing.T) {
	targets := []string{"frontend"}
	for module := range allowedImports {
		targets = append(targets, module)
	}
	slices.Sort(targets)

	for module, allowed := range allowedImports {
		for _, target := range targets {
			if target == module {
				continue
			}
			problems := checkFile(module, parseSource(t, importing(target)))
			want := 1
			if slices.Contains(allowed, target) {
				want = 0
			}
			if len(problems) != want {
				t.Errorf("%s importing %s: got %d problems (%v), want %d", module, target, len(problems), problems, want)
			}
		}
	}

	t.Run("outside this repository", func(t *testing.T) {
		source := "package x\nimport _ \"modernc.org/sqlite\"\nimport _ \"net/http\"\n"
		if problems := checkFile("internal/fault", parseSource(t, source)); len(problems) != 0 {
			t.Fatalf("problems = %v, want none", problems)
		}
	})
}

func TestCheckerRefusesAModuleWithNoRule(t *testing.T) {
	problems := checkFile("internal/newmodule", parseSource(t, "package newmodule\n"))
	if len(problems) != 1 {
		t.Fatalf("problems = %v, want exactly one", problems)
	}
}

func TestCheckerCatchesSeedTestAccount(t *testing.T) {
	source := "package x\nfunc f(id any) { _ = id.SeedTestAccount }\n"
	if problems := checkFile("internal/web", parseSource(t, source)); len(problems) != 1 {
		t.Fatalf("problems = %v, want exactly one", problems)
	}
}

// TestTableOwnersCoversMigrations ensures every table that exists after the
// SQLite migrations has a declared owner. It follows drops and renames, since
// some tables are rebuilt or replaced.
func TestTableOwnersCoversMigrations(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "sqlitedb", "migrations", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("found no migration files")
	}
	change := regexp.MustCompile(`(?i)\b(?:CREATE\s+TABLE\s+(\w+)|DROP\s+TABLE\s+(\w+)|ALTER\s+TABLE\s+(\w+)\s+RENAME\s+TO\s+(\w+))`)
	createdBy := map[string]string{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range change.FindAllStringSubmatch(strings.ToLower(string(content)), -1) {
			created, dropped, renamed, to := match[1], match[2], match[3], match[4]
			delete(createdBy, dropped)
			delete(createdBy, renamed)
			if table := created + to; table != "" {
				createdBy[table] = filepath.Base(path)
			}
		}
	}
	if len(createdBy) == 0 {
		t.Fatal("found no table in the migrations")
	}
	for table, file := range createdBy {
		if _, ok := tableOwners[table]; !ok {
			t.Errorf("%s creates table %q, which has no entry in tableOwners", file, table)
		}
	}
}

func TestCheckerCatchesAWriteToEachTable(t *testing.T) {
	statements := []string{
		"INSERT INTO %s (a) VALUES (1)",
		"UPDATE %s SET a = 1",
		"DELETE FROM %s WHERE a = 1",
	}
	for table, owner := range tableOwners {
		for _, statement := range statements {
			sql := fmt.Sprintf(statement, table)
			for _, module := range append([]string{"internal/web", "internal/cli", "internal/sqlitedb", "internal/export", "internal/backup"}, otherOwners(owner)...) {
				t.Run(module+" "+sql, func(t *testing.T) {
					problems := checkFile(module, parseSource(t, usingSQL(sql)))
					if len(problems) != 1 {
						t.Fatalf("problems = %v, want exactly one", problems)
					}
				})
			}
			t.Run(owner+" "+sql, func(t *testing.T) {
				if problems := checkFile(owner, parseSource(t, usingSQL(sql))); len(problems) != 0 {
					t.Fatalf("problems = %v, want none", problems)
				}
			})
		}
	}
}

// otherOwners returns every module that owns a table, except owner. A write
// from a module that owns other tables is the likeliest mistake.
func otherOwners(owner string) []string {
	var others []string
	for _, module := range tableOwners {
		if module != owner && !slices.Contains(others, module) {
			others = append(others, module)
		}
	}
	slices.Sort(others)
	return others
}

// The rule table itself must keep everything under internal/testkit/ and the
// sizing tool out of what ships.
func TestOnlyTheirCommandsMayImportTheDoubles(t *testing.T) {
	doubles := map[string][]string{
		"internal/testkit/imaptest":   {"internal/testkit/imaptest/cmd/", "internal/testkit/googletest/cmd/"},
		"internal/testkit/googletest": {"internal/testkit/googletest/cmd/"},
	}
	for module, allowed := range allowedImports {
		for _, target := range allowed {
			if strings.HasPrefix(target, "internal/testkit/") {
				if !slices.ContainsFunc(doubles[target], func(commands string) bool { return strings.HasPrefix(module, commands) }) {
					t.Errorf("%s may import %s", module, target)
				}
			}
			if strings.HasPrefix(target, "internal/sizing/") {
				t.Errorf("%s may import %s", module, target)
			}
		}
	}
}

// Exports leave through the web routes alone.
func TestOnlyTheWebAndTheServerMayImportExport(t *testing.T) {
	for module, allowed := range allowedImports {
		if slices.Contains(allowed, "internal/export") && module != "internal/web" && module != "internal/cli" {
			t.Errorf("%s may import internal/export", module)
		}
	}
	if !slices.Contains(allowedImports["internal/web"], "internal/export") ||
		!slices.Contains(allowedImports["internal/cli"], "internal/export") {
		t.Error("internal/web and internal/cli must be allowed to import internal/export")
	}
	if allowed, known := allowedImports["internal/testkit/exporttest"]; !known || len(allowed) != 0 {
		t.Errorf("internal/testkit/exporttest's rule = %v, %t, want no module", allowed, known)
	}
}

func TestCheckerFindsWritesInOtherForms(t *testing.T) {
	tests := []string{
		"insert into message (a) values (1)",
		"INSERT OR IGNORE INTO message (a) VALUES (1)",
		"INSERT OR REPLACE INTO message (a) VALUES (1)",
		"REPLACE INTO message (a) VALUES (1)",
		"UPDATE OR ABORT message SET a = 1",
		"INSERT INTO main.message (a) VALUES (1)",
		`INSERT INTO "message" (a) VALUES (1)`,
		"INSERT INTO [message] (a) VALUES (1)",
		"Update\n\t\tmessage\n\t\tSET a = 1",
	}
	for _, sql := range tests {
		t.Run(sql, func(t *testing.T) {
			source := fmt.Sprintf("package x\nconst query = %q\n", sql)
			if problems := checkFile("internal/web", parseSource(t, source)); len(problems) != 1 {
				t.Fatalf("problems = %v, want exactly one", problems)
			}
		})
	}
}

func TestCheckerIgnoresWhatIsNotAWrite(t *testing.T) {
	tests := []string{
		"SELECT id FROM message",
		"SELECT m.id FROM message m JOIN source_observation o ON o.id = m.latest_observation_id",
		"update the catalog",
		"please delete from the list",
		"INSERT INTO unowned_table (a) VALUES (1) ON CONFLICT(a) DO UPDATE SET a = 2",
		"message",
	}
	for _, sql := range tests {
		t.Run(sql, func(t *testing.T) {
			if problems := checkFile("internal/web", parseSource(t, usingSQL(sql))); len(problems) != 0 {
				t.Fatalf("problems = %v, want none", problems)
			}
		})
	}
}
