/**
 * Text input pieces: a labelled text field, the search field, and the reason a field was refused.
 */
import { Search } from 'lucide-preact';
import type { Ref } from 'preact';
import { Icon } from './Icon';
import { StatusShape } from './StatusShape';

/** The search field at the top of a list: a search icon inside the field, the label for screen readers. */
export function SearchField({ label, value, onInput }: { label: string; value: string; onInput: (v: string) => void }) {
  return (
    <label class="search">
      <span class="sr">{label}</span>
      <Icon of={Search} class="search-ic" />
      <input class="field" type="search" placeholder={label} value={value} autocapitalize="off" autocomplete="off"
        spellcheck={false} enterkeyhint="search" onInput={(e) => onInput(e.currentTarget.value)} />
    </label>
  );
}

/**
 * A text field with its label above it, an optional hint and the reason it was refused below it.
 * The hint and the error are tied to the input, so a screen reader reads them with it.
 */
export function TextField({ id, label, value, onInput, hint, error, mono, inputRef, enterkeyhint }: {
  id: string; label: string; value: string; onInput: (v: string) => void; hint?: string; error?: string; mono?: boolean;
  inputRef?: Ref<HTMLInputElement>; enterkeyhint?: 'go' | 'done' | 'next' | 'search' | 'send' | 'enter';
}) {
  const desc = [hint && `${id}-hint`, error && `${id}-err`].filter(Boolean).join(' ') || undefined;
  return (
    <div class="field-wrap">
      <label class="field-label" for={id}>{label}</label>
      <input id={id} ref={inputRef} class={`field${mono ? ' field-mono' : ''}`} type="text" value={value}
        autocapitalize="off" autocomplete="off" spellcheck={false} enterkeyhint={enterkeyhint}
        aria-invalid={error ? true : undefined} aria-describedby={desc} onInput={(e) => onInput(e.currentTarget.value)} />
      {hint && <p class="meta" id={`${id}-hint`}>{hint}</p>}
      {error && <FieldError id={`${id}-err`} reason={error} />}
    </div>
  );
}

/** Why something was refused: the failed shape beside the reason, in plain text colour. */
export function FieldError({ id, reason }: { id?: string; reason: string }) {
  return (
    <p class="field-err" id={id} role="alert">
      <StatusShape status="failed" />
      <span>{reason}</span>
    </p>
  );
}
