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
  /** The first paragraph without its formatting, for search engines. */
  description: string;
  /** Whether the whole page is only about the enterprise edition. */
  enterprise: boolean;
  /** Everything after the title. */
  html: string;
  sections: Section[];
  /** The page's Markdown on GitHub, at the commit the site is built from. */
  source: string;
  /** The page's address on the published site. */
  canonical: string;
}

/** A part of a page under a `##` heading. */
export interface Section {
  id: string;
  title: string;
}

export interface MenuGroup {
  title: string;
  entries: { title: string; href: string; enterprise: boolean }[];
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

/** The names of all pages, which are their file names without `.md`. */
export const pages = [...sources.keys()];

/** Headings that don't tell an operator what the section holds. */
const emptyHeading =
  /^(introduction|overview|configuration|usage|validation|troubleshooting)$/i;

/**
 * The bold words that start a page, a section, a menu entry, or a table cell
 * about something that only the enterprise edition has. They show as a badge.
 */
const enterpriseMark = "Enterprise edition.";

/** Where the site is published. */
const origin = "https://docs.mailarkiv.com";

const repositoryRoot = git("rev-parse", "--show-toplevel");
const commit = git("rev-parse", "HEAD");

/** The release the pages describe, or undefined for unreleased changes. */
export const release = process.env.MAILARKIV_VERSION || undefined;

function git(...args: string[]): string {
  return execFileSync("git", args, { encoding: "utf8" }).trim();
}

/**
 * Reads the menu from index.md, where each `##` is a group of page links.
 * Every page must be in it once, and an entry starts with the enterprise mark if
 * its page does. An entry whose page doesn't exist fails as a broken link when
 * index.md is rendered.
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
    const entry = /^- \[(.+?)\]\(([^/#)]+)\.md\): (.+)/.exec(line);
    if (!entry) {
      throw new Error(
        `docs/operator/index.md: a menu entry must read "- [Title](page.md): text", not "${line}"`,
      );
    }
    const [, title, page, text] = entry;
    if (listed.has(page)) {
      throw new Error(`docs/operator/index.md lists ${page}.md twice`);
    }
    listed.add(page);
    const enterprise = startsWithMark(text);
    const source = sources.get(page);
    if (source && startsWithMark(withoutTitle(source)) !== enterprise) {
      throw new Error(
        `docs/operator/${page}.md and its entry in docs/operator/index.md must both start with "**${enterpriseMark}**", or neither`,
      );
    }
    group.entries.push({ title, href: address(page), enterprise });
  }
  for (const page of pages) {
    if (page !== "index" && !listed.has(page)) {
      throw new Error(
        `docs/operator/${page}.md isn't listed under a "## " heading in docs/operator/index.md`,
      );
    }
  }
  return groups;
}

function startsWithMark(markdown: string): boolean {
  return markdown.startsWith(`**${enterpriseMark}** `);
}

function withoutTitle(source: string): string {
  return source.replace(/^# .*\s+/, "");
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
    if (token.type === "code" && !token.lang) {
      throw new Error(
        `${file} has a code block without a language. Use sh for commands and text for output:\n${token.text}`,
      );
    }
    if (token.type === "heading") {
      const title = plainText(token.tokens ?? []);
      // As a page's title, it's the word that operators look for.
      const isTroubleshootingPage =
        token.depth === 1 && title === "Troubleshooting";
      if (emptyHeading.test(title) && !isTroubleshootingPage) {
        throw new Error(
          `${file} has the heading "${title}". Say what the section holds, such as "Configure nginx".`,
        );
      }
    }
    if (token.type === "link") {
      const target = resolveLink(token.href, file);
      token.href =
        "page" in target ? address(target.page) + target.hash : target.url;
    }
  });

  const [heading, ...body] = tokens;
  if (heading?.type !== "heading" || heading.depth !== 1) {
    throw new Error(`${file} must start with a "# " heading`);
  }
  const title = plainText(heading.tokens ?? []);
  const opening = body.find((token) => token.type !== "space");
  if (opening?.type !== "paragraph") {
    throw new Error(
      `${file} must open with a paragraph, which search engines show`,
    );
  }
  const description = plainText(opening.tokens ?? []);
  const enterprise = startsWithMark(opening.raw);
  // The badge stands under the title instead.
  if (enterprise) opening.tokens = opening.tokens?.slice(1);
  const renderer = new PageRenderer(title);
  const html = Parser.parse(body, { renderer });
  const { id, sections } = renderer;
  return {
    id,
    title,
    description,
    enterprise,
    html,
    sections,
    source: onGitHub(`/${file}`),
    canonical: canonicalAddress(name),
  };
}

/**
 * Returns a page's Markdown, or undefined if docs/operator/ has none by that
 * name. Links between pages work on the site as they are.
 */
export function readMarkdown(name: string): string | undefined {
  const source = sources.get(name);
  if (source === undefined) return undefined;
  return replaceLinks(source, `docs/operator/${name}.md`, (target, href) =>
    "page" in target ? href : target.url,
  );
}

/**
 * Returns index.md in the format of https://llmstxt.org, which wants a summary
 * in a quote below the title.
 */
export function readLlmsTxt(): string {
  return replaceLinks(index, "docs/operator/index.md", (target) =>
    "page" in target ? `${origin}/${target.page}.md${target.hash}` : target.url,
  ).replace(/^# (.+)\n+/, "# $1\n\n> ");
}

export function canonicalAddress(page: string): string {
  return origin + address(page);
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

  override strong(token: Tokens.Strong): string {
    return token.text === enterpriseMark
      ? '<span class="edition">Enterprise edition</span>'
      : super.strong(token);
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

/** Where a link leads: to a page of the site, or to an address outside it. */
type Target = { page: string; hash: string } | { url: string };

/**
 * Finds where a link that works on GitHub leads. Kit checks the headings of
 * links between pages while it prerenders. Links to other files in the
 * repository go to GitHub.
 */
function resolveLink(href: string, file: string): Target {
  const url = new URL(href, `file:///${file}`);
  if (url.protocol !== "file:") return { url: href };

  const target = join(repositoryRoot, decodeURIComponent(url.pathname));
  if (!statSync(target, { throwIfNoEntry: false })?.isFile()) {
    throw new Error(
      `${file} links to ${href}, but the repository has no such file`,
    );
  }
  const page = /^\/docs\/operator\/([^/]+)\.md$/.exec(url.pathname);
  if (page) return { page: page[1], hash: url.hash };
  return { url: onGitHub(url.pathname) + url.hash };
}

/** Gives the links in Markdown new addresses and leaves the rest as it is. */
function replaceLinks(
  source: string,
  file: string,
  replace: (target: Target, href: string) => string,
): string {
  const hrefs = new Set<string>();
  const marked = new Marked();
  marked.walkTokens(marked.lexer(source), (token) => {
    if (token.type === "link") hrefs.add(token.href);
  });

  let replaced = source;
  for (const href of hrefs) {
    const changed = replace(resolveLink(href, file), href);
    if (changed === href) continue;
    if (!source.includes(`](${href})`)) {
      throw new Error(`${file} must write its link as [text](${href})`);
    }
    replaced = replaced.replaceAll(`](${href})`, `](${changed})`);
  }
  return replaced;
}

function onGitHub(path: string): string {
  return `https://github.com/maltehedderich/mailarkiv/blob/${commit}${path}`;
}
