/**
 * Copies text to the clipboard and says whether it worked.
 *
 * The Clipboard API alone is not enough: it refuses when the browser decides the document is
 * not focused (as in browser panes embedded in apps, such as the Claude desktop app's), or when
 * clipboard access is not granted. So a hidden text box and the older copy command go first,
 * while the click still counts as the person's own gesture, and the Clipboard API is the
 * fallback. Callers show the text to copy by hand when both fail (window.prompt is no answer:
 * embedded browsers often don't show it).
 */
export async function copyText(text: string): Promise<boolean> {
  if (copyWithCommand(text)) return true;
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

function copyWithCommand(text: string): boolean {
  const active = document.activeElement as HTMLElement | null;
  const box = document.createElement("textarea");
  box.value = text;
  box.setAttribute("readonly", "");
  box.style.cssText = "position:fixed;top:0;left:0;width:1px;height:1px;opacity:0;pointer-events:none";
  // Inside an open modal dialog only the dialog is focusable, so the box goes there.
  (active?.closest("dialog[open]") ?? document.body).appendChild(box);
  box.focus({ preventScroll: true });
  box.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch {
    ok = false;
  }
  box.remove();
  active?.focus?.({ preventScroll: true });
  return ok;
}
