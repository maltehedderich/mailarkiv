/**
 * Whether a click on a link only opens it here. The browser handles the
 * others, such as one that opens a new tab.
 */
export function isPlainClick(event: MouseEvent): boolean {
  return (
    event.button === 0 &&
    !event.metaKey &&
    !event.ctrlKey &&
    !event.shiftKey &&
    !event.altKey
  );
}
