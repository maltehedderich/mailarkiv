<script lang="ts">
  import CheckIcon from "~icons/lucide/check";
  import LinkOffIcon from "~icons/lucide/link-2-off";

  import { goto } from "$app/navigation";
  import { page } from "$app/state";

  import {
    getMessageText,
    type ContentResult,
    type MessageContent,
  } from "#lib/api.js";
  import AttachmentList from "#lib/components/AttachmentList.svelte";
  import FailedLoad from "#lib/components/FailedLoad.svelte";
  import ImageNotice from "#lib/components/ImageNotice.svelte";
  import MessageHeader from "#lib/components/MessageHeader.svelte";
  import PreviewFrame from "#lib/components/PreviewFrame.svelte";
  import { downloadOriginal, type LoadedMessage } from "#lib/message/load.js";
  import {
    BODY_CUT,
    bodyFor,
    EMBEDDED_LEFT_OUT,
    frameAddress,
    LINKS_DONT_OPEN,
    loadImages,
    NO_TEXT,
    notices,
    showBody,
    type Body,
    type BodyView,
  } from "#lib/message/view.js";
  import { CONTENT_FAILED, NOT_READ, UNREADABLE } from "#lib/message/words.js";
  import { signInPath } from "#lib/session.js";

  // One message in the sheet: its subject and facts, its attachments, its
  // body, then its embedded images. The sheet makes a new one for each
  // message it loads, so the body's choices, a save's progress, and the frame
  // start afresh.

  let {
    message,
    subjectId,
    retry,
  }: {
    message: LoadedMessage;
    subjectId: string;
    /** Reads the message again, after it failed to load. */
    retry: () => Promise<unknown>;
  } = $props();

  const content = $derived(
    message.content.kind === "ok" ? message.content.value : null,
  );
  const failure = $derived(
    message.content.kind === "failed"
      ? CONTENT_FAILED[message.content.reason]
      : message.content.kind === "unavailable"
        ? CONTENT_FAILED.unavailable
        : null,
  );
  // Another try can't bring back a message that isn't in the archive.
  const retryable = $derived(
    message.content.kind !== "failed" || message.content.reason !== "not_found",
  );

  // Files and attached messages sit above the body, so they're found without
  // scrolling past the mail. Embedded images belong to the body, so they
  // follow it. Together the two lists hold every part.
  const files = $derived(
    content?.parsed?.attachments.filter(
      (attachment) => attachment.kind !== "embedded_image",
    ) ?? [],
  );
  const images = $derived(
    content?.parsed?.attachments.filter(
      (attachment) => attachment.kind === "embedded_image",
    ) ?? [],
  );

  // The body's choices belong to this load: any new load, even of the same
  // message, starts with the HTML and without images from the internet. Raw,
  // so the content stays the object the load returned and compares equal.
  let kept = $state.raw<{ content: MessageContent; body: BodyView } | null>(
    null,
  );
  const body = $derived(content === null ? null : bodyFor(kept, content));
  const shown = $derived(
    body === null || content === null || content.parsed === null
      ? null
      : notices(body, content.parsed),
  );

  function change(next: BodyView) {
    if (content !== null) kept = { content, body: next };
  }

  // The text body, fetched with the message when it shows first, or here
  // when the administrator switches to it.
  let fetchedText = $state.raw<{
    content: MessageContent;
    result: Promise<ContentResult<string>>;
  } | null>(null);
  const text = $derived(
    fetchedText !== null && fetchedText.content === content
      ? fetchedText.result
      : message.text,
  );

  function fetchText(): Promise<ContentResult<string>> {
    if (content === null) return Promise.resolve({ kind: "unavailable" });
    const result = getMessageText(content.id);
    fetchedText = { content, result };
    return result;
  }

  function show(choice: Body) {
    if (body === null) return;
    change(showBody(body, choice));
    if (choice === "text" && text === null) void fetchText();
  }

  // Why links don't open, beside the switch while the HTML shows.
  const linksId = $props.id();
  let linksOpen = $state(false);

  $effect(() => {
    void text?.then(async (result) => {
      if (result.kind === "session_ended") await goto(signInPath(page.url));
    });
  });
</script>

<div class="view">
  {#if content !== null && body !== null}
    {const parsed = $derived(content.parsed)}
    <MessageHeader {content} entry={message.entry} {subjectId} />

    {#if parsed === null}
      {const words = $derived(
        content.processing === "unreadable" ? UNREADABLE : NOT_READ,
      )}
      <div class="notice">
        <p class="what">{words.what}</p>
        <p class="next">{words.next}</p>
        <button
          class="button"
          type="button"
          disabled={message.original === null}
          onclick={() => downloadOriginal(message)}
        >
          Download original
        </button>
      </div>
    {:else}
      {#if files.length > 0}
        <AttachmentList
          title="Attachments"
          messageId={content.id}
          attachments={files}
        />
      {/if}

      <section class="content" aria-label="Body">
        {#if body.choices.length > 1 || shown?.links}
          <div class="controls">
            <div class="bar">
              {#if body.choices.length > 1}
                <!-- The check says which is shown without relying on the
                     fill, as on an on/off filter chip. -->
                <div class="choices" role="group" aria-label="Show body as">
                  <button
                    class="button"
                    type="button"
                    aria-pressed={body.shown === "html"}
                    onclick={() => show("html")}
                  >
                    {#if body.shown === "html"}<CheckIcon />{/if}HTML
                  </button>
                  <button
                    class="button"
                    type="button"
                    aria-pressed={body.shown === "text"}
                    onclick={() => show("text")}
                  >
                    {#if body.shown === "text"}<CheckIcon />{/if}Plain text
                  </button>
                </div>
              {/if}
              {#if shown?.links}
                <button
                  class="button ghost links"
                  type="button"
                  aria-expanded={linksOpen}
                  aria-controls={linksId}
                  onclick={() => (linksOpen = !linksOpen)}
                >
                  <LinkOffIcon />{LINKS_DONT_OPEN.ask}
                </button>
              {/if}
            </div>
            {#if shown?.links}
              <p class="links-why" id={linksId} hidden={!linksOpen}>
                {LINKS_DONT_OPEN.why[shown.links]}
              </p>
            {/if}
          </div>
        {/if}

        {#if shown?.remoteImages}
          <ImageNotice
            loaded={shown.remoteImages === "loaded"}
            onload={() => change(loadImages(body))}
          />
        {/if}
        {#if shown?.embeddedImagesLeftOut}
          <div class="notice"><p class="what">{EMBEDDED_LEFT_OUT}</p></div>
        {/if}
        {#if shown?.truncated}
          <div class="notice">
            <p class="what">{BODY_CUT.what}</p>
            <button
              class="button"
              type="button"
              onclick={() => downloadOriginal(message)}
            >
              {BODY_CUT.action}
            </button>
          </div>
        {/if}

        {#if body.shown === "html"}
          <PreviewFrame src={frameAddress(body) ?? ""} />
        {:else if body.shown === "text" && text !== null}
          {#await text}
            <p class="quiet" role="status">Loading the text…</p>
          {:then result}
            {#if result.kind === "ok"}
              <!-- Rendered as text: Svelte escapes it and never turns addresses into links. -->
              <div class="plain" dir="auto">{result.value}</div>
            {:else if result.kind !== "session_ended"}
              {const words = $derived(
                result.kind === "failed"
                  ? CONTENT_FAILED[result.reason]
                  : CONTENT_FAILED.unavailable,
              )}
              <FailedLoad
                retry={fetchText}
                what={words.what}
                next={words.next}
              />
            {/if}
          {/await}
        {:else}
          <p class="quiet">
            {NO_TEXT}{#if parsed.encrypted}
              It's encrypted. Its parts are in the attachment list.{/if}
          </p>
        {/if}
      </section>

      {#if images.length > 0}
        <AttachmentList
          title="Embedded images"
          messageId={content.id}
          attachments={images}
        />
      {/if}
    {/if}
  {:else if failure !== null}
    <FailedLoad
      retry={retryable ? retry : null}
      what={failure.what}
      next={failure.next}
    />
  {/if}
</div>

<style>
  .view {
    display: grid;
    gap: var(--space-24);
  }

  .view > :global(.attachments),
  .content {
    padding-top: var(--space-24);
    border-top: 1px solid var(--line);
  }

  .content {
    display: grid;
    gap: var(--space-12);
  }

  /* The answer sits closer to its question than to the band below it. */
  .controls {
    display: grid;
    gap: var(--space-8);
  }

  /* The switch, then why links don't open, a quiet second to it. Where the
     row is narrow, the question wraps under the switch. */
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-8) var(--space-20);
  }

  .choices {
    display: flex;
    gap: var(--space-4);
  }

  .choices [aria-pressed="true"] {
    background: var(--fill-3);
    color: var(--text-1);
  }

  .choices :global(.icon),
  .links :global(.icon) {
    width: var(--icon-size-small);
    height: var(--icon-size-small);
  }

  /* Pulled in by its padding, so its icon starts on the content's edge
     wherever it starts a line, as "Show N more" does. After the switch, its
     icon sits the row's gap from it, and its focus ring clears it. */
  .links {
    margin-inline-start: calc(-1 * var(--space-10));
    color: var(--text-3);
  }

  .links:hover {
    color: var(--text-1);
  }

  .links-why {
    max-width: 72ch;
    color: var(--text-3);
  }

  /* Compact inside the message sheet's own padding. */
  .notice {
    padding: var(--space-12);
  }

  /* In a box like the HTML frame's, in the monospace font, so the mail's
     words never read as MailArkiv's own and fixed-width tables keep their
     columns. At most 72 characters fit a line inside the box. */
  .plain {
    max-width: calc(72ch + 2 * var(--space-16) + 2px);
    padding: var(--space-16);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-medium);
    color: var(--text-1);
    font-family: var(--font-mono);
    font-size: var(--size-body);
    line-height: var(--leading-body);
    font-variant-ligatures: none;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }

  .quiet {
    color: var(--text-3);
  }
</style>
