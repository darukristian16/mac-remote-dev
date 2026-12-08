/** How long ago something happened, in the Console's short form: "12 s ago", "3 min ago", "2 h ago". */
export function ago(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s} s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min ago`;
  return `${Math.round(m / 60)} h ago`;
}

/** A time of day in the device's own 12 or 24 h form, two-digit hours: "09:37", "09:37 AM". */
export const clock = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' });
const day = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short' });
const dayYear = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

/** When something happened, as a day and a time: "Today, 09:37", "Yesterday, 21:10", "7 Dec, 21:10", "7 Dec 2025, 21:10". */
export function when(d: Date, now = new Date()): string {
  const midnight = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((midnight(now) - midnight(d)) / 86_400_000);
  const date = days === 0 ? 'Today' : days === 1 ? 'Yesterday' : (d.getFullYear() === now.getFullYear() ? day : dayYear).format(d);
  return `${date}, ${clock.format(d)}`;
}
