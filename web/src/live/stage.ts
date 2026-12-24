/** How one browser stands large: its steps beside it or under it, whichever leaves the picture more room. */

export interface Room {
  width: number;
  height: number;
}

export interface Staged {
  beside: boolean;
  /** Of the picture. */
  width: number;
  height: number;
}

export const STEPS_WIDE = 270;
export const STEPS_HIGH = 220;
export const BETWEEN = 16;

function fit(aspect: number, width: number, height: number): Room {
  const across = Math.max(0, Math.min(width, height * aspect));
  return { width: Math.floor(across), height: Math.floor(across / aspect) };
}

export function stage(room: Room, aspect: number): Staged {
  const beside = fit(aspect, room.width - STEPS_WIDE - BETWEEN, room.height);
  const above = fit(aspect, room.width, room.height - STEPS_HIGH - BETWEEN);
  return above.width > beside.width ? { beside: false, ...above } : { beside: true, ...beside };
}
