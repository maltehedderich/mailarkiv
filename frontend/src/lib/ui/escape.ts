interface Answer {
  dialog: HTMLDialogElement;
  close: () => void;
}

/** What Escape does for each modal that answers it here, the top one last. */
const answers: Answer[] = [];

/**
 * Gives Escape to `close` while `dialog` is the top one, until the returned
 * function is called. For a modal that may refuse to close: Chrome lets a page
 * stop only the first `cancel` event after a click or another key, so the
 * second Escape in a row would close the dialog whatever the page says.
 */
export function answerEscape(
  dialog: HTMLDialogElement,
  close: () => void,
): () => void {
  const answer = { dialog, close };
  if (answers.length === 0) document.addEventListener("keydown", onkeydown);
  answers.push(answer);
  return () => {
    const at = answers.indexOf(answer);
    if (at === -1) return;
    answers.splice(at, 1);
    if (answers.length === 0)
      document.removeEventListener("keydown", onkeydown);
  };
}

function onkeydown(event: KeyboardEvent) {
  if (event.key !== "Escape" || event.isComposing || event.defaultPrevented)
    return;
  // One that has just closed stays here until its close event.
  const top = answers.findLast(({ dialog }) => dialog.open);
  if (top === undefined) return;
  event.preventDefault();
  // Held down, it would ask and take the question back again and again.
  if (!event.repeat) top.close();
}
