/**
 * An on/off switch (DESIGN.md: 52×32 visually, a 76×56 hit area). Blue when on, never green: a
 * switch says what the owner asked for, the status beside it says what is happening. `busy` shows
 * a spinner in the thumb while the change is under way (DESIGN.md: busy is a spinner in the control).
 */
export function Switch({ on, busy, disabled, label, onChange }: {
  on: boolean; busy?: boolean; disabled?: boolean; label: string; onChange: (on: boolean) => void;
}) {
  return (
    <button type="button" class="switch" role="switch" aria-checked={on} aria-busy={busy || undefined} aria-label={label}
      disabled={disabled} onClick={() => onChange(!on)}>
      {busy && <span class="spin spin-sm" aria-hidden="true" />}
    </button>
  );
}
