// Checks that what the documentation says still matches the repository: links in
// every Markdown file, and the commands, options, and messages in the operator
// pages. How a page is written is checked by the site's build instead, in
// src/lib/guide.server.ts. Prints every problem and exits with code 1 if there
// is one.

import { execFileSync, spawnSync } from "node:child_process";
import { readFileSync, statSync } from "node:fs";
import { basename, dirname, join } from "node:path";
import GithubSlugger from "github-slugger";
import { Marked, Parser, TextRenderer, type Token, type Tokens } from "marked";

process.chdir(join(import.meta.dirname, "../.."));

/** Headings that released versions and mailarkiv.com link to. */
const linkedFromOutside = {
  file: "docs/OPERATIONS.md",
  headings: ["the-key", "receive-mail-over-smtp", "startup"],
};

/** Operator pages that released versions link to on the site. */
const pagesLinkedFromTheApp = [
  "key",
  "imap",
  "smtp",
  "smtp-microsoft-365",
  "google-mailboxes",
];

/** Names that the server logs or records, and the operator pages that explain each one. */
const loggedNames = [
  {
    kind: "startup cause",
    file: "internal/cli/serve.go",
    pattern: /^\tcause\w+ += "(\w+)"$/gm,
    pages: ["startup", "troubleshooting"],
  },
  {
    kind: "failure category",
    file: "internal/opstatus/opstatus.go",
    pattern: /Category\{name: "(\w+)"/g,
    pages: ["logs", "troubleshooting"],
  },
  {
    kind: "mailbox problem",
    file: "internal/collect/category.go",
    pattern: /Category\{"(\w+)"/g,
    pages: ["imap", "troubleshooting"],
  },
  {
    kind: "SMTP refusal",
    file: "internal/intake/refusals.go",
    pattern: /Reason\{"(\w+)"\}/g,
    pages: ["logs"],
  },
  {
    kind: "SMTP refusal",
    file: "internal/smtpserver/server.go",
    pattern: /Refusal\{"(\w+)"\}/g,
    pages: ["logs"],
  },
  {
    kind: "access log action",
    file: "internal/accesslog/accesslog.go",
    pattern: /Action\{"(\w+)"\}/g,
    pages: ["access-log-records"],
  },
];

/** Table columns that quote MailArkiv word for word. */
const quotingColumns = new Set(["What you see", "category", "cause", "msg"]);

/** What those columns quote from Linux, systemd, Postfix, and the enterprise edition. */
const fromOtherPrograms = new Set([
  "permission denied",
  "status=217/USER",
  "status=226/NAMESPACE",
  "Server certificate not verified",
  "provider sign-in started",
  "provider sign-in failed",
  // Google's sign-in page and token endpoint
  "redirect_uri_mismatch",
  "org_internal",
  "invalid_client",
  "deleted_client",
  "disabled_client",
  "unauthorized_client",
]);

/** The page that lists every command and option of the usage text. */
const commandReference = "commands";

/** The server starts this one itself, so the usage text leaves it out. */
const internalCommand = "parse-worker";

const problems = new Set<string>();

interface Document {
  file: string;
  /** All tokens, including the ones inside lists, tables, and links. */
  tokens: Token[];
  /** The anchors GitHub gives the headings. */
  anchors: Set<string>;
}

// Folders that start with a dot hold templates and skills of other tools.
const documents = listFiles("*.md")
  .filter((file) => !file.startsWith("."))
  .map(readDocument);
const pages = new Map(
  documents
    .filter(({ file }) => dirname(file) === "docs/operator")
    .map((page) => [basename(page.file, ".md"), page]),
);

checkLinks();
checkCommands();
checkShellSyntax();
checkLoggedNames();
checkQuotes();

for (const problem of problems) console.error(problem);
if (problems.size > 0) process.exit(1);
console.log(
  `Checked ${documents.length} Markdown files, ${pages.size} of them operator pages.`,
);

function checkLinks() {
  const anchors = new Map(documents.map((d) => [d.file, d.anchors]));
  for (const { file, tokens } of documents) {
    for (const token of tokens) {
      if (token.type !== "link" && token.type !== "image") continue;
      const url = new URL(token.href, `file:///${file}`);
      if (url.protocol !== "file:") continue;
      const target = decodeURIComponent(url.pathname).slice(1);
      if (!statSync(target || ".", { throwIfNoEntry: false })) {
        problems.add(`${file}: links to ${token.href}, which doesn't exist`);
      } else if (
        url.hash &&
        anchors.get(target)?.has(decodeURIComponent(url.hash.slice(1))) ===
          false
      ) {
        problems.add(
          `${file}: links to ${token.href}, but that page has no such heading`,
        );
      }
    }
  }

  const { file, headings } = linkedFromOutside;
  for (const heading of headings) {
    if (!anchors.get(file)?.has(heading)) {
      problems.add(
        `${file}: must keep the heading for #${heading}, which released versions or mailarkiv.com link to`,
      );
    }
  }
  for (const page of pagesLinkedFromTheApp) {
    if (!pages.has(page)) {
      problems.add(
        `docs/operator/${page}.md: must exist, because released versions link to https://docs.mailarkiv.com/${page}`,
      );
    }
  }
}

/** Compares the commands and options in the pages with the usage text. */
function checkCommands() {
  const [, synopsis, options] = find(
    "internal/cli/cli.go",
    /usage = `Usage:\n(.+?)\n\nOptions:\n(.+?)\n\n/s,
  );
  const commands = new Map<string, Set<string>>();
  // A line that is indented further continues the command before it.
  for (const line of synopsis.replace(/\n {3,}/g, " ").split("\n")) {
    const command = /^ {2}mailarkiv ([a-z]+(?: [a-z][a-z-]*)*)/.exec(line)?.[1];
    if (!command) {
      throw new Error(`Can't read this line of the usage text: ${line}`);
    }
    const known = commands.get(command) ?? new Set();
    commands.set(command, known.union(optionsIn(line)));
  }

  const listedCommands = new Set<string>();
  const listedOptions = new Set<string>();
  for (const [page, { file, tokens }] of pages) {
    const isReference = page === commandReference;
    for (const code of codeIn(tokens)) {
      if (isReference) {
        for (const option of optionsIn(code)) listedOptions.add(option);
      }
      // The program's name can carry an image's version. It's also the name of
      // a user, as in `sudo -u mailarkiv rm`, and of a Compose service, which
      // the program's name follows.
      const calls = code.matchAll(
        /(?<!-u )\bmailarkiv(?::[\w.]+)? (?!mailarkiv)([a-z][a-z-]*(?![^\s|<>;&])[^\n|<>;&]*)/g,
      );
      for (const [, call] of calls) {
        const words = call.trim().split(/\s+/);
        const command = [words.slice(0, 2).join(" "), words[0]].find((name) =>
          commands.has(name),
        );
        if (!command) {
          if (words[0] === internalCommand) continue;
          problems.add(
            `${file}: "mailarkiv ${call.trim()}" isn't a command in the usage text`,
          );
          continue;
        }
        if (isReference) listedCommands.add(command);
        for (const option of optionsIn(call)) {
          if (!commands.get(command)?.has(option)) {
            problems.add(`${file}: "mailarkiv ${command}" has no ${option}`);
          }
        }
      }
    }
  }

  for (const command of commands.keys()) {
    if (!listedCommands.has(command)) {
      problems.add(
        `docs/operator/${commandReference}.md: doesn't list "mailarkiv ${command}"`,
      );
    }
  }
  for (const option of optionsIn(options)) {
    if (!listedOptions.has(option)) {
      problems.add(
        `docs/operator/${commandReference}.md: doesn't list ${option}`,
      );
    }
  }
}

/** Has bash parse every `sh` block without running it. */
function checkShellSyntax() {
  for (const { file, tokens } of pages.values()) {
    for (const token of tokens) {
      if (token.type !== "code" || token.lang !== "sh") continue;
      const bash = spawnSync("bash", ["-n"], {
        input: token.text,
        encoding: "utf8",
      });
      if (bash.error) throw bash.error;
      if (bash.status !== 0) {
        problems.add(
          `${file}: bash can't read this block: ${bash.stderr.trim()}\n${token.text}`,
        );
      }
    }
  }
}

function checkLoggedNames() {
  for (const { kind, file, pattern, pages: names } of loggedNames) {
    const found = [...readFileSync(file, "utf8").matchAll(pattern)];
    if (found.length === 0) {
      throw new Error(`${file} has no ${kind} that matches ${pattern}`);
    }
    for (const name of names) {
      const page = pages.get(name);
      if (!page) throw new Error(`docs/operator/${name}.md doesn't exist`);
      const code = new Set(codeIn(page.tokens).map(withoutField));
      for (const [, logged] of found) {
        if (!code.has(logged)) {
          problems.add(
            `${page.file}: doesn't explain the ${kind} \`${logged}\` from ${file}`,
          );
        }
      }
    }
  }
}

/** Looks for the words in quoting columns in the code that shows them. */
function checkQuotes() {
  const product = listFiles(
    "cmd",
    "internal",
    "frontend/src",
    "mailarkiv-search/src",
  )
    .filter((file) => /\.(go|rs|svelte|ts)$/.test(file))
    .filter((file) => !/_test\.go$|\.test\.ts$|\/testkit\//.test(file))
    .map((file) => readFileSync(file, "utf8"))
    .join("\n")
    // Long sentences wrap in Svelte files.
    .replace(/\s+/g, " ");

  for (const { file, tokens } of pages.values()) {
    for (const token of tokens) {
      if (token.type !== "table") continue;
      const { header, rows } = token as Tokens.Table;
      for (const [column, cell] of header.entries()) {
        if (!quotingColumns.has(plainText(cell.tokens))) continue;
        for (const row of rows) {
          // Code, bold, and quoted words, such as `lock`, **Quiet**, and "Off."
          const quotes = row[column].text.matchAll(
            /`([^`]+)`|\*\*([^*]+)\*\*|"([^"]+)"/g,
          );
          for (const [, code, bold, quoted] of quotes) {
            const words = withoutField(code ?? bold ?? quoted);
            if (!product.includes(words) && !fromOtherPrograms.has(words)) {
              problems.add(
                `${file}: quotes "${words}", which isn't in the code. If another program says it, add it to fromOtherPrograms in docs/site/check.ts`,
              );
            }
          }
        }
      }
    }
  }
}

/** Lists files that Git tracks or would add, so a new page counts at once. */
function listFiles(...patterns: string[]): string[] {
  const listed = execFileSync(
    "git",
    [
      "ls-files",
      "-z",
      "--cached",
      "--others",
      "--exclude-standard",
      "--",
      ...patterns,
    ],
    { encoding: "utf8" },
  );
  // Git still lists a deleted file until the deletion is staged.
  return listed
    .split("\0")
    .filter((file) => file && statSync(file, { throwIfNoEntry: false }));
}

function readDocument(file: string): Document {
  const marked = new Marked();
  const slugger = new GithubSlugger();
  const tokens: Token[] = [];
  const anchors = new Set<string>();
  marked.walkTokens(marked.lexer(readFileSync(file, "utf8")), (token) => {
    tokens.push(token);
    if (token.type === "heading") {
      anchors.add(slugger.slug(plainText(token.tokens ?? [])));
    }
  });
  return { file, tokens, anchors };
}

function plainText(tokens: Token[]): string {
  return new Parser().parseInline(tokens, new TextRenderer());
}

/** Returns code blocks and code in sentences, with continued lines joined. */
function codeIn(tokens: Token[]): string[] {
  return tokens.flatMap((token) =>
    token.type === "code" || token.type === "codespan"
      ? [token.text.replace(/\\\n\s*/g, "")]
      : [],
  );
}

function optionsIn(text: string): Set<string> {
  return new Set(text.match(/(?<![\w-])--[a-z][a-z-]*|\bMAILARKIV_[A-Z_]+/g));
}

/** Turns a field as the log writes it, `"cause":"lock"`, into its value. */
function withoutField(code: string): string {
  return /^"\w+":"(.+)"$/.exec(code)?.[1] ?? code;
}

function find(file: string, pattern: RegExp): RegExpExecArray {
  const match = pattern.exec(readFileSync(file, "utf8"));
  if (!match) throw new Error(`${file} has nothing that matches ${pattern}`);
  return match;
}
