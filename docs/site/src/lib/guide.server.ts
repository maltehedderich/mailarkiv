import { execFileSync } from "node:child_process";
import { statSync } from "node:fs";
import { basename, join } from "node:path";
import GithubSlugger from "github-slugger";
import {
  Marked,
  Parser,
  Renderer,
  TextRenderer,
  type Token,
  type Tokens,
} from "marked";
import index from "../../../operator/index.md?raw";

export interface Page {
  id: string;
  title: string;
  /** Everything after the title. */
  html: string;
  sections: Section[];
  /** The page's Markdown on GitHub, at the commit the site is built from. */
  source: string;
}

/** A part of a page under a `##` heading. */
export interface Section {
  id: string;
  title: string;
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

/** The release the pages describe, or undefined for unreleased changes. */
export const release = process.env.MAILARKIV_VERSION || undefined;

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

  const marked = new Marked();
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

  const [heading, ...body] = tokens;
  if (heading?.type !== "heading" || heading.depth !== 1) {
    throw new Error(`${file} must start with a "# " heading`);
  }
  const title = plainText(heading.tokens ?? []);
  const renderer = new PageRenderer(title);
  const html = Parser.parse(body, { renderer });
  const { id, sections } = renderer;
  return { id, title, html, sections, source: onGitHub(`/${file}`) };
}

/** Adds what the plain HTML of a page lacks: anchors, scroll boxes, and Copy. */
class PageRenderer extends Renderer {
  readonly id: string;
  readonly sections: Section[] = [];
  readonly #slugger = new GithubSlugger();
  /** The last heading, which names the boxes below it for screen readers. */
  #heading: string;

  constructor(title: string) {
    super();
    this.id = this.#slugger.slug(title);
    this.#heading = this.id;
  }

  override heading({ tokens, depth }: Tokens.Heading): string {
    const title = plainText(tokens);
    const id = this.#slugger.slug(title);
    this.#heading = id;
    if (depth === 2) this.sections.push({ id, title });
    return `<h${depth} id="${id}">${this.parser.parseInline(tokens)}</h${depth}>\n`;
  }

  override table(token: Tokens.Table): string {
    return this.#scrollBox(super.table(token));
  }

  // Content.svelte makes the button work, and content.css hides it when
  // scripts are off.
  override code(token: Tokens.Code): string {
    return `<div class="code">${this.#scrollBox(super.code(token))}<button class="button small copy" type="button" data-pagefind-ignore>Copy</button></div>\n`;
  }

  // An option or a path stays on one line, because a break after a hyphen
  // reads as a space. Longer code has to wrap, or it would leave a phone.
  override codespan(token: Tokens.Codespan): string {
    const html = super.codespan(token);
    return token.text.length > 30
      ? html.replace("<code>", '<code class="wrap">')
      : html;
  }

  /** A box that scrolls sideways when its content is wider than the page. */
  #scrollBox(html: string): string {
    return `<div class="scroll" role="group" aria-labelledby="${this.#heading}" tabindex="0">${html}</div>\n`;
  }
}

function plainText(tokens: Token[]): string {
  return new Parser().parseInline(tokens, new TextRenderer());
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
  return onGitHub(url.pathname) + url.hash;
}

function onGitHub(path: string): string {
  return `https://github.com/maltehedderich/mailarkiv/blob/${commit}${path}`;
}
