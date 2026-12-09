/**
 * The size, in cells, this device last saw a session's terminal at. A new or resumed session starts
 * at it, so Claude draws its first screen once at the width it will be read at, not at the Console's
 * 120 columns and again here. Kept in the browser, so the Phone and the Laptop each have their own.
 */
const KEY = 'console.term-size';

export interface TermSize { cols: number; rows: number }

export function saveTermSize(cols: number, rows: number) {
  try { localStorage.setItem(KEY, JSON.stringify({ cols, rows })); } catch { /* private mode */ }
}

/** What to add to a start or resume request: the last size seen, or nothing (the Console then starts at its own). */
export function lastTermSize(): Partial<TermSize> {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '');
    return Number.isInteger(v?.cols) && Number.isInteger(v?.rows) ? { cols: v.cols, rows: v.rows } : {};
  } catch { return {}; }
}
