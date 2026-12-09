import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { X } from 'lucide-preact';
import { Icon } from './Icon';
import { closeSheet } from '../nav';

/**
 * Runs reset each time a sheet that stayed mounted opens again, so it starts clean. Not at mount: its
 * state is new then, and a reset after the first frame (effects run after it, and a busy page's frame
 * is late) would wipe what was typed in the meantime.
 */
export function useResetOnReopen(open: boolean, reset: () => void) {
  const was = useRef(open);
  useEffect(() => {
    if (open && !was.current) reset();
    was.current = open;
  }, [open]);
}

/**
 * A sheet: rises from the bottom on the Phone, centred at Laptop width. Closes with its X, a tap on the
 * backdrop, Escape, or Android Back. The grab handle is drawn now; dragging it arrives with Gestures.
 * `open` false plays the closing motion before the sheet leaves.
 */
export function Sheet({ title, open, children }: { title: string; open: boolean; children: ComponentChildren }) {
  const [shown, setShown] = useState(open);
  const ref = useRef<HTMLDivElement>(null);
  const reduced = typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;

  useEffect(() => {
    if (open) { setShown(true); return; }
    if (!shown) return;
    if (reduced) { setShown(false); return; }
    const t = setTimeout(() => setShown(false), parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--dur-move')) || 0);
    return () => clearTimeout(t);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const opener = document.activeElement as HTMLElement | null;
    ref.current?.focus();
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') closeSheet(); };
    addEventListener('keydown', onKey);
    return () => { removeEventListener('keydown', onKey); if (opener?.isConnected) opener.focus({ preventScroll: true }); };
  }, [open]);

  if (!shown) return null;
  return (
    <div class={`backdrop${open ? '' : ' leaving'}`} onClick={(e) => { if (e.target === e.currentTarget) closeSheet(); }}>
      <div class="sheet" role="dialog" aria-modal="true" aria-label={title} tabIndex={-1} ref={ref}>
        <div class="sheet-grab" aria-hidden="true" />
        <div class="sheet-head">
          <h2>{title}</h2>
          <button type="button" class="iconbtn" onClick={closeSheet} aria-label="Close">
            <Icon of={X} size="bar" />
          </button>
        </div>
        <div class="sheet-body">{children}</div>
      </div>
    </div>
  );
}
