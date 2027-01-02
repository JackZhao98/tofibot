/**
 * The headline of a reasoning summary for the status line: its last bold
 * title when complete, otherwise its last complete short sentence.
 * Stream chunks can end mid-sentence, so only text closed by sentence
 * punctuation is shown; the caller falls back to a plain "Thinking".
 */
export function thinkingHeadline(text: string): string {
  const bold = [...text.matchAll(/\*\*([^\*\n]{2,80})\*\*/g)].at(-1)?.[1]?.replace(/[_`#]/g, "").trim() ?? "";
  if (bold) return bold;
  const sentences = text
    .replace(/[*_`#]/g, "")
    .split(/(?<=[.!?\u3002\uff01\uff1f])\s+/)
    .map(sentence => sentence.trim())
    .filter(sentence => /[.!?\u3002\uff01\uff1f]$/.test(sentence));
  const last = sentences.at(-1)?.replace(/[.!?\u3002\uff01\uff1f]+$/, "").trim() ?? "";
  if (last.length < 4 || last.length > 80 || /https?:\/\//.test(last)) return "";
  return last;
}
