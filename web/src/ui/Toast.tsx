/**
 * The toast: a short word on what was just done, above the tabs, with at most one action (Undo). It
 * leaves on its own: after 3 s, or 6 s when it has an action.
 */
import { Store, useStore } from '../store';

export interface Toast { message: string; action?: { label: string; run: () => void } }

const toast = new Store<Toast | null>(null);
let timer = 0;

/** Takes the toast away: what it offered to undo is no longer the last thing done. */
export function hideToast() {
  clearTimeout(timer);
  toast.set(null);
}

export function showToast(t: Toast) {
  clearTimeout(timer);
  toast.set(t);
  timer = window.setTimeout(() => toast.set(null), t.action ? 6000 : 3000);
}

export function ToastHost() {
  const t = useStore(toast);
  // The live region stays in the page, so a screen reader hears what appears in it.
  return (
    <div class="toasts" role="status">
      {t && (
        <div class="toast">
          <span>{t.message}</span>
          {t.action && (
            <button type="button" class="btn" onClick={() => { const run = t.action!.run; toast.set(null); run(); }}>{t.action.label}</button>
          )}
        </div>
      )}
    </div>
  );
}
