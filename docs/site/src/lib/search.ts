/** The parts of Pagefind's browser API that this site uses. */
interface Pagefind {
  init(): Promise<void>;
  /** Waits for a pause in typing. Returns null if a later call replaced it. */
  debouncedSearch(
    term: string,
  ): Promise<{ results: { data(): Promise<PagefindPage> }[] } | null>;
}

interface PagefindPage {
  /** `edition` is there when the page is only about the enterprise edition. */
  meta: { title: string; edition?: string };
  sub_results: PagefindSection[];
}

/** The part of a page from one heading to the next. */
interface PagefindSection {
  title: string;
  url: string;
  /** HTML with the text escaped and each match in a <mark>. */
  excerpt: string;
  locations: number[];
}

export interface Match {
  page: string;
  /** Whether the whole page is only about the enterprise edition. */
  enterprise: boolean;
  /** Missing when the match is in the page's introduction. */
  section: string | undefined;
  href: string;
  excerptHtml: string;
}

export interface Matches {
  /** How many pages match, which can be more than are listed. */
  pages: number;
  best: Match[];
}

const listed = 10;

let pagefind: Promise<Pagefind> | undefined;

/** Loads the search script and index. They exist only in a built site. */
export function loadSearch(): Promise<Pagefind> {
  pagefind ??= (async () => {
    // Pagefind writes this file after Vite has finished, so Vite can't resolve it.
    const script = "/pagefind/pagefind.js";
    const loaded = (await import(/* @vite-ignore */ script)) as Pagefind;
    await loaded.init();
    return loaded;
  })();
  return pagefind;
}

/** Finds pages for a term, or returns null if a later search replaced this one. */
export async function searchGuide(term: string): Promise<Matches | null> {
  const found = await (await loadSearch()).debouncedSearch(term);
  if (!found) return null;
  const pages = await Promise.all(
    found.results.slice(0, listed).map((result) => result.data()),
  );
  return { pages: found.results.length, best: pages.map(bestMatch) };
}

/** Picks the section with the most matches, so the link leads to the answer. */
function bestMatch(page: PagefindPage): Match {
  const section = page.sub_results.reduce((best, next) =>
    next.locations.length > best.locations.length ? next : best,
  );
  const inIntroduction = section.title === page.meta.title;
  // Pagefind takes addresses from file names. /backup is in backup.html.
  const href = section.url.replace(/\.html(?=#|$)/, "");
  return {
    page: page.meta.title,
    enterprise: page.meta.edition !== undefined,
    section: inIntroduction ? undefined : section.title,
    href: inIntroduction ? href.replace(/#.*/, "") : href,
    excerptHtml: section.excerpt,
  };
}
