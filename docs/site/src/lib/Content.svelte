<script lang="ts">
  import "#lib/styles/content.css";

  let { html }: { html: string } = $props();

  let announcement = $state("");

  function enhance(content: HTMLElement) {
    const boxes = [...content.querySelectorAll<HTMLElement>(".scroll")];

    // The built HTML makes every box a keyboard stop, so each one can be
    // scrolled without scripts. A box with nothing to scroll needs no stop.
    const resized = new ResizeObserver(() => {
      for (const box of boxes) {
        if (box.scrollWidth > box.clientWidth) box.tabIndex = 0;
        else box.removeAttribute("tabindex");
      }
    });
    for (const box of boxes) {
      resized.observe(box);
      // The content widens on its own when the fonts arrive.
      if (box.firstElementChild) resized.observe(box.firstElementChild);
    }

    for (const button of content.querySelectorAll<HTMLElement>(".copy")) {
      button.addEventListener("click", () => copy(button));
    }
    return () => resized.disconnect();
  }

  async function copy(button: HTMLElement) {
    const code = button.parentElement?.querySelector("pre");
    if (!code) return;
    announcement = "";
    try {
      // The HTML ends with a line break that the Markdown doesn't have. Pasted
      // into a terminal, it would run the command at once.
      await navigator.clipboard.writeText(code.textContent.replace(/\n$/, ""));
      button.textContent = "Copied";
      announcement = "Copied";
    } catch {
      getSelection()?.selectAllChildren(code);
      button.textContent = "Selected";
      announcement =
        "The browser didn't allow copying. The text is selected, so you can copy it yourself.";
    }
    setTimeout(() => (button.textContent = "Copy"), 2000);
  }
</script>

<!-- The HTML comes from this repository's own Markdown, never from a user. -->
{#key html}
  <div class="content" {@attach enhance}>{@html html}</div>
{/key}
<p class="visually-hidden" role="status">{announcement}</p>
