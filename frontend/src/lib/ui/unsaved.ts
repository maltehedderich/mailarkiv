import { beforeNavigate, goto } from "$app/navigation";

/**
 * Guards a form in a drawer whose address opened it: leaving asks before it
 * throws away what was typed, and waits for a save to be answered. Call it
 * while the component starts.
 */
export function guardForm(form: {
  dialog: () => HTMLDialogElement | undefined;
  /** Something was typed or chosen. */
  dirty: () => boolean;
  saving: () => boolean;
  /** Asks, then calls `discard` once the administrator agrees. */
  ask: (discard: () => void) => void;
}): {
  /** Closes the drawer, for Close, Cancel, and a click on the scrim. */
  close: () => void;
  /** Handles `<dialog oncancel>`, which Escape fires. */
  oncancel: (event: Event) => void;
  /** Lets the next navigation pass, once the form is saved. */
  release: () => void;
  /** Guards again, for each opening. */
  hold: () => void;
} {
  let released = false;

  beforeNavigate((navigation) => {
    // Session expiry must always be able to remove the signed-in page.
    if (
      !form.dialog()?.open ||
      released ||
      navigation.to?.url.pathname === "/sign-in"
    )
      return;
    if (!form.saving() && !form.dirty()) return;
    navigation.cancel();
    // Leaving the document uses the browser's own unload confirmation.
    if (form.saving() || navigation.type === "leave") return;
    form.ask(() => {
      released = true;
      if (navigation.type === "popstate") {
        window.history.go(navigation.delta);
      } else if (navigation.to !== null) {
        if (navigation.willUnload)
          window.location.href = navigation.to.url.href;
        else void goto(navigation.to.url, { reset: false });
      }
    });
  });

  // A save that ends unseen could add a source nobody knows about, so the
  // drawer stays until it's answered.
  function close() {
    if (form.saving()) return;
    if (form.dirty()) form.ask(() => form.dialog()?.close());
    else form.dialog()?.close();
  }

  return {
    close,
    oncancel: (event) => {
      event.preventDefault();
      close();
    },
    release: () => (released = true),
    hold: () => (released = false),
  };
}
