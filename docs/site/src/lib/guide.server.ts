import { execFileSync } from "node:child_process";
import { statSync } from "node:fs";
import { basename, join } from "node:path";
import GithubSlugger from "github-slugger";
import { Marked } from "marked";
import index from "../../../operator/index.md?raw";

export interface Page {
  title: string;
  html: string;
}

export interface MenuGroup {
  title: string;
  entries: { title: string; href: string }[];
}

const sources = new Map(
  Object.entries(
    import.meta.glob<string>("../../../operator/*.md", {
      query: "?raw",
      import: "default",
      eager: true,
    }),
  ).map(([path, source]) => [basename(path, ".md"), source]),
);

const repositoryRoot = git("rev-parse", "--show-toplevel");
const commit = git("rev-parse", "HEAD");

function git(...args: string[]): string {
  return execFileSync("git", args, { encoding: "utf8" }).trim();
}

/**
 * Reads the menu from index.md, where each `##` is a group of page links.
 * Every page must be in it once. Kit reports an entry whose page doesn't exist.
 */
export function readMenu(): MenuGroup[] {
  const groups: MenuGroup[] = [];
  const listed = new Set<string>();
  for (const line of index.split("\n")) {
    if (line.startsWith("## ")) {
      groups.push({ title: line.slice(3), entries: [] });
      continue;
    }
    // Lists before the first group belong to the introduction.
    const group = groups.at(-1);
    if (!group || !line.startsWith("- ")) continue;
    const entry = /^- \[(.+?)\]\(([^/#)]+)\.md\): ./.exec(line);
    if (!entry) {
      throw new Error(
        `docs/operator/index.md: a menu entry must read "- [Title](page.md): text", not "${line}"`,
      );
    }
    const [, title, page] = entry;
    if (listed.has(page)) {
      throw new Error(`docs/operator/index.md lists ${page}.md twice`);
    }
    listed.add(page);
    group.entries.push({ title, href: address(page) });
  }
  for (const page of sources.keys()) {
    if (page !== "index" && !listed.has(page)) {
      throw new Error(
        `docs/operator/${page}.md isn't listed under a "## " heading in docs/operator/index.md`,
      );
    }
  }
  return groups;
}

/** Renders a page, or returns undefined if docs/operator/ has none by that name. */
export function readPage(name: string): Page | undefined {
  const source = sources.get(name);
  if (source === undefined) return undefined;

  const file = `docs/operator/${name}.md`;
  if (/^---\r?\n/.test(source)) {
    throw new Error(`${file} starts with front matter, which GitHub shows`);
  }

  const slugger = new GithubSlugger();
  let title: string | undefined;
  const marked = new Marked({
    renderer: {
      heading({ tokens, depth }) {
        const text = this.parser.parseInline(tokens, this.parser.textRenderer);
        if (depth === 1) title ??= text;
        const id = slugger.slug(text);
        return `<h${depth} id="${id}">${this.parser.parseInline(tokens)}</h${depth}>\n`;
      },
    },
  });
  // Not marked.parse(), which adds a request to report the error to marked's
  // authors to every error thrown inside it.
  const tokens = marked.lexer(source);
  marked.walkTokens(tokens, (token) => {
    if (token.type === "html") {
      throw new Error(
        `${file} contains raw HTML: ${token.raw.trim()}\nWrite plain Markdown, and put text such as <name> in backticks.`,
      );
    }
    if (token.type === "link") token.href = resolveLink(token.href, file);
  });
  const html = marked.parser(tokens);
  if (title === undefined) throw new Error(`${file} has no "# " heading`);
  return { title, html };
}

function address(page: string): string {
  return page === "index" ? "/" : `/${page}`;
}

/**
 * Turns a link that works on GitHub into one that works on the site. Links
 * between pages become site addresses, which Kit checks while it prerenders.
 * Links to other files in the repository go to GitHub.
 */
function resolveLink(href: string, file: string): string {
  const url = new URL(href, `file:///${file}`);
  if (url.protocol !== "file:") return href;

  const page = /^\/docs\/operator\/([^/]+)\.md$/.exec(url.pathname);
  if (page) return address(page[1]) + url.hash;

  const target = join(repositoryRoot, decodeURIComponent(url.pathname));
  if (!statSync(target, { throwIfNoEntry: false })?.isFile()) {
    throw new Error(
      `${file} links to ${href}, but the repository has no such file`,
    );
  }
  return `https://github.com/maltehedderich/mailarkiv/blob/${commit}${url.pathname}${url.hash}`;
}
