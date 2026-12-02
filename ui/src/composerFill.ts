/** Puts a ready message in the composer and focuses it with the caret at the end. Sends nothing: the person edits and sends. */
export function focusComposerEnd(message: string): void {
  requestAnimationFrame(() => {
    const box = document.querySelector<HTMLTextAreaElement>("form.composer textarea");
    box?.focus();
    box?.setSelectionRange(message.length, message.length);
  });
}
