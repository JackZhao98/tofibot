/** The memory the next Memory page should scroll to: the chat marker's "Open" sets it, the page takes it once. */
let pending: string | null = null;
export const focusMemoryOnOpen = (id: string) => { pending = id; };
export const takeMemoryFocus = () => { const id = pending; pending = null; return id; };
