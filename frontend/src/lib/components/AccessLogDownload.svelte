<script lang="ts">
  import DownloadIcon from "~icons/lucide/download";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import { NOT_DOWNLOADED } from "#lib/access-log/words.js";
  import { fetchFile, saveFile } from "#lib/download/save.js";
  import { signInPath } from "#lib/session.js";
  import { failureWords } from "#lib/toasts/words.js";

  // Saves the records on every page as one CSV file. The page shows why one
  // wasn't saved, because this sits in the header, which has no room.

  let {
    address,
    onfailure,
  }: {
    address: string;
    /** Null when a new try starts. */
    onfailure: (words: { what: string; next: string } | null) => void;
  } = $props();

  let busy = $state(false);

  // Off while it runs, not disabled, so focus stays on it.
  async function download() {
    if (busy) return;
    busy = true;
    onfailure(null);
    const result = await fetchFile(address, () => {});
    busy = false;
    if (result.kind === "ok") saveFile(result.file, "mailarkiv-access-log.csv");
    if (result.kind === "failed") {
      onfailure(failureWords(result.reason, NOT_DOWNLOADED));
    }
    if (result.kind === "session_ended") await goto(signInPath(page.url));
  }
</script>

<button
  class="button ghost"
  type="button"
  aria-label={busy ? "Downloading CSV" : "Download CSV"}
  aria-disabled={busy ? "true" : undefined}
  onclick={download}
>
  <DownloadIcon />
  <span class="label">
    <span class={{ unused: busy }}>Download CSV</span><span
      class={{ unused: !busy }}
    >
      Downloading…
    </span>
  </span>
</button>

<style>
  button {
    flex: none;
  }

  /* As wide as the longer of its words, so the pager never moves. */
  .label {
    display: inline-grid;
  }

  .label > span {
    grid-area: 1 / 1;
  }

  .unused {
    visibility: hidden;
  }

  /* Beside the pager there is room for the icon alone. */
  @media (max-width: 720px) {
    button {
      width: var(--control-height-touch);
      padding: 0;
    }

    .label {
      display: none;
    }
  }
</style>
