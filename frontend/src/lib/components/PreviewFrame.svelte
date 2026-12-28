<script lang="ts">
  // The HTML body, in a frame with every sandbox restriction and no allow-
  // token: no script, plugin, form, popup, top navigation, or access to
  // MailArkiv's origin. The server's policy for the frame's address says the
  // same, so the address opened in a tab is isolated too.

  let { src }: { src: string } = $props();

  let frame = $state<HTMLIFrameElement>();
  /** Focus is in the mail, so keys go there and not to the sheet. */
  let focused = $state(false);

  // Chromium matches neither :focus nor :focus-within on a frame whose
  // document holds focus. The page loses focus to the frame and gets it back
  // when focus leaves, so it checks then which element holds focus. Focus
  // stays in the frame when the pointer leaves it, because moving it out would
  // break copying a selection from the mail.
  function track() {
    setTimeout(() => {
      focused = frame !== undefined && document.activeElement === frame;
    });
  }
</script>

<svelte:window onblur={track} onfocus={track} />

<!-- A new frame for each address: changing a frame's src would add an entry
     to the tab's history, and Back would only reload the preview. -->
{#key src}
  <iframe
    bind:this={frame}
    class={{ focused }}
    sandbox=""
    referrerpolicy="no-referrer"
    title="Message body"
    {src}
  ></iframe>
{/key}

<style>
  /* A sandboxed frame can't report its height or width, so the content
     scrolls inside it, sideways too where the mail is wider. Scaling it to
     fit would break mail that is already responsive. The message sheet sets
     --frame-height, so the frame fills the sheet below its toolbar once
     scrolled to. */
  iframe {
    display: block;
    width: 100%;
    height: var(--frame-height, 70vh);
    min-height: 320px;
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-medium);
    background: var(--mail-surface);
    /* Match the white --mail-surface instead of inheriting dark from :root,
       so scrollbars and canvas matching stay light in the dark theme. */
    color-scheme: light;
  }

  /* Keys go to the mail while it has focus, so the ring shows where they go,
     whether focus came by Tab or by a click. */
  iframe:focus,
  iframe.focused {
    outline: 2px solid var(--focus);
    outline-offset: 2px;
  }
</style>
