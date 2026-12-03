/** The one fact the eager bundle needs about Web Push: whether this device receives pushes (webPush.ts sets it). */
let active = false;
export function pushActive(): boolean { return active; }
export function setPushActive(on: boolean): void { active = on; }
