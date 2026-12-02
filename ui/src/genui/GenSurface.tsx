import * as RadioGroup from "@radix-ui/react-radio-group";
import { useEffect, useState } from "react";
import { api, ApiError } from "../api";
import { Button } from "../ds/Button/Button";
import { Checkbox } from "../ds/Checkbox/Checkbox";
import { DataTable } from "../ds/DataTable/DataTable";
import { Progress } from "../ds/Progress/Progress";
import { Tabs } from "../ds/Tabs/Tabs";
import { Tag } from "../ds/Tag/Tag";
import { TofiIcon } from "../icons";
import { useTranslation } from "../i18n";
import { MiniChart, chartColor } from "./MiniChart";
import { cellText, choiceMessage, parseSpec, type Cell, type GenComponent } from "./spec";
import "./gen-ui.css";

type Of<T extends GenComponent["type"]> = Extract<GenComponent, { type: T }>;
const FOLD_ROWS = 10;

function useNarrow() {
  const [narrow, setNarrow] = useState(() => typeof matchMedia === "function" && matchMedia("(max-width: 560px)").matches);
  useEffect(() => {
    if (typeof matchMedia !== "function") return;
    const query = matchMedia("(max-width: 560px)");
    const on = () => setNarrow(query.matches);
    query.addEventListener("change", on);
    return () => query.removeEventListener("change", on);
  }, []);
  return narrow;
}

const isNumber = (c: Cell) => typeof c === "number";

function GenTable({ block }: { block: Of<"table"> }) {
  const { t } = useTranslation("mail");
  const [all, setAll] = useState(false);
  const rows = all ? block.rows : block.rows.slice(0, FOLD_ROWS);
  const columns = block.columns.map((c, i) => {
    const numeric = block.rows.length > 0 && block.rows.every(r => r[i] == null || isNumber(r[i]));
    return { key: String(i), label: c.label, align: (c.align === "end" || numeric ? "right" : "left") as "left" | "right", mono: numeric };
  });
  const data = rows.map((r, ri) => Object.fromEntries([["id", ri], ...r.map((c, i) => [String(i), typeof c === "number" ? c.toLocaleString() : cellText(c)])]));
  return <div className={`tb-gen-table${all ? " is-open" : ""}${columns.length > 3 ? " is-wide" : ""}`}>
    {block.caption && <p className="tb-gen-caption">{block.caption}</p>}
    <DataTable columns={columns} rows={data} label={block.caption || t("genui.table")} empty={t("genui.no_rows")} />
    {block.rows.length > FOLD_ROWS && <div className="tb-gen-foot"><Button variant="ghost" size="sm" aria-expanded={all} onClick={() => setAll(v => !v)}>{all ? t("genui.show_fewer") : t("genui.show_all", { count: block.rows.length })}</Button></div>}
  </div>;
}

function GenKeyValue({ block }: { block: Of<"key_value"> }) {
  return <dl className="tb-gen-kv">{block.items.map((it, i) => <div key={i}><dt>{it.label}</dt><dd>{it.value}</dd></div>)}</dl>;
}

function GenChoice({ block, conversationId }: { block: Of<"choice">; conversationId?: string }) {
  const { t } = useTranslation("mail");
  const [picked, setPicked] = useState<string[]>([]);
  const [state, setState] = useState<"idle" | "busy" | "sent" | "error">("idle");
  const done = state === "sent";
  const toggle = (id: string, on: boolean) => setPicked(prev => on ? [...prev, id] : prev.filter(p => p !== id));
  async function submit() {
    if (!conversationId || !picked.length) return;
    setState("busy");
    try {
      await api.sendMessage(conversationId, { content: choiceMessage(block, picked), client_message_id: crypto.randomUUID() });
      setState("sent");
    } catch (cause) { setState(cause instanceof ApiError || cause instanceof Error ? "error" : "error"); }
  }
  const label = (o: Of<"choice">["options"][number]) => <><span className="tb-gen-opt-label">{o.label}</span>{o.description && <span className="tb-gen-opt-desc">{o.description}</span>}</>;
  return <div className={`tb-gen-choice${done ? " is-done" : ""}`}>
    {block.prompt && <p className="tb-gen-prompt" id={`gen-${block.id}`}>{block.prompt}</p>}
    {block.mode === "single"
      ? <RadioGroup.Root className="tb-gen-opts" aria-labelledby={block.prompt ? `gen-${block.id}` : undefined} disabled={done} value={picked[0] ?? ""} onValueChange={v => setPicked([v])}>
          {block.options.map(o => <label key={o.id} className={`tb-gen-opt${picked.includes(o.id) ? " is-selected" : ""}`}><RadioGroup.Item className="tb-gen-radio" value={o.id}><RadioGroup.Indicator className="tb-gen-radio-dot" /></RadioGroup.Item><span className="tb-gen-opt-text">{label(o)}</span></label>)}
        </RadioGroup.Root>
      : <div className="tb-gen-opts" role="group" aria-labelledby={block.prompt ? `gen-${block.id}` : undefined}>
          {block.options.map(o => <div key={o.id} className={`tb-gen-opt${picked.includes(o.id) ? " is-selected" : ""}`}><Checkbox checked={picked.includes(o.id)} disabled={done} onChange={on => toggle(o.id, on)}><span className="tb-gen-opt-text">{label(o)}</span></Checkbox></div>)}
        </div>}
    <div className="tb-gen-foot tb-gen-actions">
      {done ? <span className="tb-gen-sent" role="status"><TofiIcon name="check" size={16} variant="filled" />{t("genui.sent")}</span>
        : <>{state === "error" && <span className="tb-gen-error" role="alert">{t("genui.failed")}</span>}<Button variant="primary" size="sm" disabled={!picked.length || !conversationId} busy={state === "busy"} onClick={() => void submit()}>{block.submit_label || t("genui.submit")}</Button></>}
    </div>
  </div>;
}

function GenChart({ block }: { block: Of<"chart"> }) {
  const { t } = useTranslation("mail");
  const label = block.title || t("genui.chart");
  return <div className="tb-gen-chartwrap">
    {block.title && <p className="tb-gen-caption">{block.title}</p>}
    {block.series.every(s => !s.points.length) ? <p className="tb-gen-empty">{t("genui.no_data")}</p> : <MiniChart kind={block.kind} series={block.series} label={label} xLabel={block.x_label} yLabel={block.y_label} />}
    {block.series.length > 1 && <ul className="tb-gen-legend">{block.series.map((s, i) => <li key={i}><i style={{ background: chartColor(i) }} />{s.name}</li>)}</ul>}
    <table className="tb-gen-sr"><caption>{label}</caption><tbody>{block.series.map((s, i) => <tr key={i}><th scope="row">{s.name}</th>{s.points.map((p, j) => <td key={j}>{p.x}: {p.y}</td>)}</tr>)}</tbody></table>
  </div>;
}

function GenChecklist({ block }: { block: Of<"checklist"> }) {
  const { t } = useTranslation("mail");
  const done = block.items.filter(i => i.state === "done").length;
  const pct = block.items.length ? (done / block.items.length) * 100 : 0;
  return <div className={`tb-gen-checklist${done === block.items.length ? " is-complete" : ""}`}>
    {block.title && <p className="tb-gen-caption">{block.title}</p>}
    {block.items.length ? <Progress value={pct} label={t("genui.progress", { done, total: block.items.length })} showValue ariaLabel={block.title || t("genui.progress", { done, total: block.items.length })} /> : <p className="tb-gen-empty">{t("genui.no_items")}</p>}
    <ul className="tb-gen-steps">{block.items.map((it, i) => <li key={i} data-state={it.state}>
      <span className="tb-gen-mark" aria-hidden="true">{it.state === "done" ? <TofiIcon name="check" size={14} variant="filled" /> : null}</span>
      <span className="tb-gen-step-text">{it.label}{it.note && <small>{it.note}</small>}</span>
      <span className="tb-gen-sr">{t(`genui.state_${it.state}`)}</span></li>)}</ul>
  </div>;
}

function GenComparison({ block }: { block: Of<"comparison"> }) {
  const { t } = useTranslation("mail");
  const narrow = useNarrow();
  const recommended = <Tag className="tb-gen-rec">{t("genui.recommended")}</Tag>;
  if (narrow) {
    const tabs = block.options.map((o, i) => ({ value: String(i), label: o.name }));
    return <div className="tb-gen-compare">{block.caption && <p className="tb-gen-caption">{block.caption}</p>}
      <Tabs tabs={tabs} label={block.caption || t("genui.comparison")}>{v => { const i = Number(v); return <>{block.options[i]?.recommended && recommended}<dl className="tb-gen-kv">{block.rows.map((r, ri) => <div key={ri}><dt>{r.label}</dt><dd>{cellText(r.values[i])}</dd></div>)}</dl></>; }}</Tabs></div>;
  }
  return <div className="tb-gen-compare">{block.caption && <p className="tb-gen-caption">{block.caption}</p>}
    <div className="tb-gen-scroll" role="region" aria-label={block.caption || t("genui.comparison")} tabIndex={0}>
      <table className="tb-gen-cmp"><thead><tr><td />{block.options.map((o, i) => <th key={i} scope="col" className={o.recommended ? "is-rec" : undefined}>{o.recommended && recommended}<span>{o.name}</span></th>)}</tr></thead>
        <tbody>{block.rows.map((r, ri) => <tr key={ri}><th scope="row">{r.label}</th>{block.options.map((o, i) => <td key={i} className={o.recommended ? "is-rec" : undefined}>{cellText(r.values[i])}</td>)}</tr>)}</tbody></table>
    </div></div>;
}

function Block({ block, conversationId }: { block: GenComponent; conversationId?: string }) {
  switch (block.type) {
    case "table": return <GenTable block={block} />;
    case "key_value": return <GenKeyValue block={block} />;
    case "choice": return <GenChoice block={block} conversationId={conversationId} />;
    case "chart": return <GenChart block={block} />;
    case "checklist": return <GenChecklist block={block} />;
    case "comparison": return <GenComparison block={block} />;
    default: return null;
  }
}

/** A Bot-authored surface: validated JSON rendered with client components only. Input stays in this component until a
 *  choice is submitted, which posts one plain message into the conversation. */
export function GenSurface({ spec, fallback, conversationId }: { spec: unknown; fallback: string; conversationId?: string }) {
  const { t } = useTranslation("mail");
  const parsed = parseSpec(spec);
  if (!parsed) return <div className="tb-gen"><pre className="tb-gen-fallback">{fallback}</pre></div>;
  return <section className="tb-gen" aria-label={parsed.title || t("genui.card")}>
    {parsed.title && <h4 className="tb-gen-title">{parsed.title}</h4>}
    {parsed.components.map((block, i) => <div className="tb-gen-block" key={i}><Block block={block} conversationId={conversationId} /></div>)}
  </section>;
}
