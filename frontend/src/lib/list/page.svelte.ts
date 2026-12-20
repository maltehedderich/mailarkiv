import { tick } from "svelte";

import { goto, refreshAll } from "$app/navigation";
import { page } from "$app/state";

import type { ApiResult, MessagePage } from "#lib/api.js";
import { signInPath } from "#lib/session.js";
import { focusRecoveredHeading } from "#lib/ui/focus.svelte.js";

import { DeletionFocus } from "./deletion-focus.svelte.js";
import { pageHref, pastTheEndHref, wantedPage } from "./pages.js";
import { ListSheet } from "./sheet.svelte.js";
import type { ListRows } from "./steps.js";

export interface ListSource {
  session: ApiResult<unknown>;
  pageParam: string | null;
  messages: Promise<ApiResult<MessagePage>>;
}

export interface ListOverride {
  active: () => boolean;
  rows: () => ListRows;
  turnTo: (page: number) => string;
}

/**
 * Shared controller for paged message lists (Messages and Processing
 * problems): settles streaming list loads, derives the pager across page
 * turns, and coordinates the message sheet, history drawer, and post-close /
 * post-deletion focus restoration.
 */
export class ListPage {
  #data: () => ListSource;
  #heading: () => HTMLElement | undefined;
  #override?: ListOverride;
  #settled = $state<{
    pageParam: string | null;
    result: ApiResult<MessagePage>;
  } | null>(null);
  /** A message whose row gets focus once the list arrives. */
  #rowToFocus: string | null = null;
  #deletionFocus: DeletionFocus;
  readonly sheet: ListSheet;

  constructor(options: {
    data: () => ListSource;
    heading: () => HTMLElement | undefined;
    /** Optional override while search results replace the list. */
    override?: ListOverride;
  }) {
    this.#data = options.data;
    this.#heading = options.heading;
    this.#override = options.override;

    this.sheet = new ListSheet({
      rows: () => {
        if (this.#overridden()) return this.#override!.rows();
        const source = "list";
        if (this.list === null) return { source, kind: "loading" };
        if (this.list.kind !== "ok") return { source, kind: "failed" };
        return { source, kind: "rows", ...this.list.value };
      },
      turnTo: (to) =>
        this.#overridden()
          ? this.#override!.turnTo(to)
          : pageHref(page.url, to),
    });

    this.#deletionFocus = new DeletionFocus({
      rows: () =>
        this.#overridden()
          ? null
          : this.list === null
            ? undefined
            : this.list.kind === "ok"
              ? this.list.value
              : null,
      openId: () => this.sheet.openId,
      focusRow: (id) => this.focusRow(id),
      heading: this.#heading,
    });

    $effect(() => {
      const { pageParam, messages } = this.#data();
      let current = true;
      void messages.then(async (result) => {
        if (!current) return;
        const before = this.#settled?.result.kind;
        this.#settled = { pageParam, result };
        if (result.kind === "session_ended") {
          await goto(signInPath(page.url));
          return;
        }
        if (result.kind === "ok") {
          const href = pastTheEndHref(page.url, result.value);
          if (href !== null) await goto(href, { replace: true });
        }
        // The history or the sheet closed before its row arrived. Anything
        // focused since keeps focus. A row the page doesn't hold leaves focus
        // on the heading.
        if (this.#rowToFocus !== null) {
          const id = this.#rowToFocus;
          this.#rowToFocus = null;
          await tick();
          if (document.activeElement === document.body && !this.focusRow(id)) {
            this.#heading()?.focus();
          }
        }
        // Try again went away with the failed-load block, so focus moves on
        // purpose instead of falling to the page.
        if (before === "unavailable" && result.kind === "ok") {
          await focusRecoveredHeading(this.#heading());
        }
        await this.#deletionFocus.arrived();
      });
      return () => {
        current = false;
      };
    });
  }

  #overridden(): boolean {
    return this.#override?.active() ?? false;
  }

  /** The settled result for the current `?page`, or null while loading. */
  readonly list: ApiResult<MessagePage> | null = $derived.by(() =>
    this.#settled !== null && this.#settled.pageParam === this.#data().pageParam
      ? this.#settled.result
      : null,
  );

  /** Total from the latest settled list, kept across page turns. */
  readonly settledTotal: number | null = $derived(
    this.#settled?.result.kind === "ok"
      ? this.#settled.result.value.total
      : null,
  );

  readonly wanted: number | null = $derived.by(() =>
    wantedPage(this.#data().pageParam),
  );

  /** Whether the list table (or its skeleton rows) shows. */
  readonly tableShown: boolean = $derived.by(
    () =>
      this.#data().session.kind === "ok" &&
      this.list?.kind !== "unavailable" &&
      !(this.list?.kind === "ok" && this.list.value.total === 0),
  );

  // While another page loads, the pager shows it at once from the address and
  // the last total, keeping the arrows steady on a slow archive. A page past
  // the end shows no range and moves back once its answer arrives.
  readonly pager: { page: number; pageSize: number; total: number } | null =
    $derived.by(() => {
      if (
        this.#data().session.kind !== "ok" ||
        this.#settled?.result.kind !== "ok"
      ) {
        return null;
      }
      if (this.list?.kind === "ok") {
        const { page: num, pageSize, total, items } = this.list.value;
        return items.length > 0 ? { page: num, pageSize, total } : null;
      }
      if (this.list !== null || this.wanted === null) return null;
      const { pageSize, total } = this.#settled.result.value;
      return (this.wanted - 1) * pageSize < total
        ? { page: this.wanted, pageSize, total }
        : null;
    });

  /** Document title reflecting `?page=N` so screen readers hear page turns. */
  title(base: string): string {
    return this.wanted !== null && this.wanted > 1
      ? `${base}, page ${this.#data().pageParam}`
      : base;
  }

  // The list streams, so the load settles before the list arrives. Try again
  // waits for the list too, or a second press would send a second request.
  readonly retry = async (): Promise<void> => {
    await refreshAll();
    await this.#data().messages;
  };

  focusRow(id: string): boolean {
    const row = document.getElementById(`history-${id}`);
    if (row === null) return false;
    row.focus({ preventScroll: true });
    row.closest("li")?.scrollIntoView({ block: "nearest" });
    return true;
  }

  // Focus returns to the row the sheet showed last, or to the row taking its
  // place after a deletion. If the list is still streaming, defers until it
  // arrives; if the row isn't on the shown page, falls back to the heading.
  readonly closeSheet = async (
    last: string | null,
    deleted: boolean,
  ): Promise<void> => {
    await this.sheet.close();
    if (deleted) {
      this.#deletionFocus.closed(last);
      return;
    }
    if (last === null || this.focusRow(last)) return;
    if (!this.#overridden() && this.list === null) this.#rowToFocus = last;
    else this.#heading()?.focus();
  };

  // The history drawer closed by Escape, Close, Back, or a scrim click.
  readonly closeHistory = async (): Promise<void> => {
    if (this.sheet.closeHistory()) return;
    const url = new URL(page.url.href);
    const id = url.searchParams.get("message");
    if (id === null) return;
    if (document.activeElement === document.body && !this.focusRow(id)) {
      this.#rowToFocus = id;
    }
    url.searchParams.delete("message");
    await goto(url.pathname + url.search, { reset: false });
  };
}
