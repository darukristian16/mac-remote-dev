import type { LucideIcon } from 'lucide-preact';

/**
 * A Lucide icon at one of the two sizes DESIGN.md allows: `bar` (22px: tab bar, app bars, FAB) or
 * `row` (18px: rows, chips, buttons). Always 1.75 stroke, outline only, hidden from screen readers:
 * the control it sits in carries the label.
 */
export function Icon({ of: Of, size = 'row', class: cls }: { of: LucideIcon; size?: 'bar' | 'row'; class?: string }) {
  return <Of class={`ic ic-${size}${cls ? ' ' + cls : ''}`} size={size === 'bar' ? 22 : 18} strokeWidth={1.75} aria-hidden="true" />;
}
