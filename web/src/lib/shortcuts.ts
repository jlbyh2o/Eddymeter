/**
 * Reports whether a single-key shortcut should leave a key press alone:
 * one with a modifier, one already handled, or one typed into a form
 * control, an editable element, or an open dialog, menu, or list.
 */
export function ignoreShortcut(event: KeyboardEvent): boolean {
  if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) {
    return true;
  }
  const target = event.target;
  if (!(target instanceof HTMLElement)) {
    return false;
  }
  return (
    target.tagName === "INPUT" ||
    target.tagName === "TEXTAREA" ||
    target.tagName === "SELECT" ||
    target.isContentEditable ||
    target.closest('[contenteditable="true"], [role="dialog"], [role="menu"], [role="listbox"]') !==
      null
  );
}
