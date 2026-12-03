/** Read a message aloud with the browser's own speech synthesis. Loaded on first use; no server, no audio leaves the device. */
import { copyableMessageText } from "./chat/ChatPane";
import type { Message } from "./types";

let speaking = "";

export function readAloud(message: Message, language: string): void {
  const synth = window.speechSynthesis;
  if (!synth) return;
  // A second press on the message that is speaking stops it.
  if (synth.speaking && speaking === message.id) { synth.cancel(); speaking = ""; return; }
  synth.cancel();
  const text = copyableMessageText(message).replace(/```[\s\S]*?```/g, " ").replace(/[#*_`>|]/g, " ").replace(/\[([^\]]+)\]\([^)]+\)/g, "$1");
  const utterance = new SpeechSynthesisUtterance(text);
  if (language) utterance.lang = language;
  utterance.onend = () => { if (speaking === message.id) speaking = ""; };
  speaking = message.id;
  synth.speak(utterance);
}
