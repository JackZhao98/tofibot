/** The client-owned catalog. The server validates the same shapes (internal/app/ui_surface.go); the renderer still
 *  narrows defensively because a stored surface may come from an older or newer server. */
export type Cell = string | number | null;
export type GenComponent =
  | { type: "table"; caption?: string; columns: { label: string; align?: "start" | "end" }[]; rows: Cell[][] }
  | { type: "key_value"; items: { label: string; value: string }[] }
  | { type: "choice"; id: string; prompt?: string; mode: "single" | "multi"; options: { id: string; label: string; description?: string }[]; submit_label?: string }
  | { type: "chart"; kind: "line" | "bar"; title?: string; x_label?: string; y_label?: string; series: { name: string; points: { x: string; y: number }[] }[] }
  | { type: "checklist"; title?: string; items: { label: string; state: "done" | "active" | "pending"; note?: string }[] }
  | { type: "comparison"; caption?: string; options: { name: string; recommended?: boolean }[]; rows: { label: string; values: Cell[] }[] };
export type GenSpec = { title?: string; components: GenComponent[] };

export const cellText = (cell: Cell | undefined): string => cell == null ? "" : String(cell);

/** What a submitted choice says to the run: one plain line a person can read in the thread, ending in the machine-readable ids. */
export function choiceMessage(block: Extract<GenComponent, { type: "choice" }>, picked: string[]): string {
  const labels = block.options.filter(o => picked.includes(o.id)).map(o => o.label);
  return `${block.prompt?.trim() || block.id}: ${labels.join(", ")} [choice ${block.id}: ${picked.join(", ")}]`;
}

export function parseSpec(raw: unknown): GenSpec | null {
  if (typeof raw !== "object" || raw === null) return null;
  const list = (raw as { components?: unknown }).components;
  if (!Array.isArray(list)) return null;
  return { title: typeof (raw as GenSpec).title === "string" ? (raw as GenSpec).title : undefined, components: list.filter((c): c is GenComponent => typeof c === "object" && c !== null && typeof (c as { type?: unknown }).type === "string") };
}
