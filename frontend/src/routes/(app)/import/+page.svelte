<script lang="ts">
  import { onDestroy } from "svelte";

  import { beforeNavigate, goto, refreshAll } from "$app/navigation";
  import { page } from "$app/state";

  import { getSession } from "#lib/api.js";
  import ImportBox from "#lib/components/ImportBox.svelte";
  import { choose } from "#lib/import/choose.js";
  import { isBusy, type ImportStep } from "#lib/import/step.js";
  import { upload } from "#lib/import/upload.js";
  import { signInPath } from "#lib/session.js";
  import {
    dismissToast,
    IMPORT_KEY,
    showToast,
  } from "#lib/toasts/store.svelte.js";

  let mounted = true;
  onDestroy(() => {
    mounted = false;
  });

  // The page owns the import. Its result is a toast, so it outlives a visit to
  // another page, and the toast's link opens the message on the list.
  let step = $state<ImportStep>({ kind: "ready" });
  const busy = $derived(isBusy(step));

  const LEAVE =
    "An import is still running. If you leave now, the file may not be archived.";

  function chooseFiles(files: File[]) {
    const choice = choose(files);
    if (choice.kind === "chosen") step = { kind: "chosen", file: choice.file };
    if (choice.kind === "refused") {
      step = { kind: "refused", reason: choice.reason };
    }
  }

  async function startImport() {
    if (step.kind !== "chosen") return;
    const { file } = step;
    // The last result stays until the next import starts.
    dismissToast(IMPORT_KEY);
    step = { kind: "uploading", file, fraction: 0 };
    // A session that ended opens sign-in before any byte is sent. Only a
    // marked 401 changes anything. After any other result the upload goes
    // ahead, and its own answer decides the outcome.
    const session = await getSession();
    if (!mounted) return;
    if (session.kind === "session_ended") {
      step = { kind: "chosen", file };
      await goto(signInPath(page.url));
      return;
    }
    const result = await upload(file, {
      onProgress: (fraction) => {
        if (step.kind === "uploading") {
          step = { kind: "uploading", file, fraction };
        }
      },
      onUploaded: () => {
        step = { kind: "storing", file };
      },
    });
    if (result.outcome === "session_ended") {
      if (!mounted) return;
      step = { kind: "chosen", file };
      await goto(signInPath(page.url));
      return;
    }
    // The box moves focus to Choose a file if Import had it, and leaves focus
    // anywhere else alone.
    step = { kind: "ready" };
    showToast({ kind: "import", fileName: file.name, result });
    // Left for another page, so this one doesn't navigate.
    if (!mounted) return;
    // A failed import can add to the problem count beside Status.
    await refreshAll();
  }

  // Closing the tab may stop the upload. In-app navigation lets an upload
  // finish and report through the shared toast store.
  beforeNavigate((navigation) => {
    if (!busy || navigation.type === "leave") return;
    if (navigation.to?.url.pathname === page.url.pathname) return;
    if (!confirm(LEAVE)) navigation.cancel();
  });

  function warnBeforeUnload(event: BeforeUnloadEvent) {
    if (busy) event.preventDefault();
  }
</script>

<svelte:head>
  <title>Import · MailArkiv</title>
</svelte:head>

<svelte:window onbeforeunload={warnBeforeUnload} />

<main>
  <header>
    <h1>Import</h1>
  </header>

  <div class="body">
    <ImportBox {step} onchoose={chooseFiles} onimport={startImport} />
    <p class="note">
      An import adds one message. To archive a mailbox as new mail arrives,
      <a href="/sources">add a source</a>.
    </p>
  </div>
</main>

<style>
  header {
    display: flex;
    align-items: center;
    height: var(--header-height);
    padding: 0 var(--header-inset);
    border-bottom: 1px solid var(--line);
  }

  h1 {
    font-size: var(--size-section);
    font-weight: var(--weight-strong);
    letter-spacing: var(--tracking-section);
  }

  .body {
    display: grid;
    gap: var(--space-12);
    max-width: var(--content-width);
    margin: 0 auto;
    padding: var(--space-24);
  }

  .note {
    color: var(--text-3);
    font-size: var(--size-label);
    line-height: var(--leading-label);
  }

  @media (max-width: 720px) {
    header {
      padding: 0 var(--space-16);
    }

    .body {
      padding: var(--space-16);
    }
  }
</style>
