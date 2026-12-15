import type { AvatarConfig } from "../tofi-avatar";
export type WorkingClip = "type" | "find" | "write" | "rush";
export const clips: Record<WorkingClip, { name: string; seconds: number }>;
export type WorkingCat = { setConfig(config: Partial<AvatarConfig>): void; play(clip: WorkingClip): void; destroy(): void };
export function createWorkingCat(canvas: HTMLCanvasElement, options: { config: Partial<AvatarConfig>; clip?: WorkingClip; still?: boolean; onLost?: () => void }): WorkingCat;
