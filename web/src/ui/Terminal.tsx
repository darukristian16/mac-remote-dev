/**
 * A live terminal (xterm.js) joined to one Claude session's tmux session over a WebSocket: binary
 * messages carry the terminal's bytes both ways, a text message {"cols","rows"} says the terminal's
 * size. Colours and type come from the tokens (DESIGN.md), read again when the theme changes. The
 * server closes with 4000 when the session ended and 4001 when the Console turned off (a session in
 * the owner's own tmux runs on there); any other close is retried.
 *
 * On a touch screen a bar under the terminal holds the keys a phone keyboard lacks and a composer:
 * a native text field (dictation, autocorrect) whose Send types the text into Claude, then Enter, and
 * whose Insert types it without Enter. Its 📎 sends a file or photo to the Host (the device's own
 * picker: camera, photos, files) and adds the path it landed at to the text, unsent. The Host takes
 * files only for sessions the Console started (attachable).
 */
import { useEffect, useRef, useState } from 'preact/hooks';
import { ArrowDown, ArrowUp, CornerDownLeft, Paperclip, type LucideIcon } from 'lucide-preact';
import { FieldError } from './Field';
import { Icon } from './Icon';
import { Section } from './Page';
import { Terminal as XTerm } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { UnicodeGraphemesAddon } from '@xterm/addon-unicode-graphemes';
import '@xterm/xterm/css/xterm.css';
import { theme } from '../theme';
import { useStore } from '../store';
import { saveTermSize } from '../termsize';

export type TerminalState = 'connecting' | 'open' | 'ended' | 'off' | 'retrying';

/** How long to wait before attaching again after the connection dropped. */
const RETRY_MS = 1500;
/** Lines kept for scrolling back; tmux keeps the session's own history. */
const SCROLLBACK = 5000;

function tokenTheme() {
  const cs = getComputedStyle(document.documentElement);
  const v = (name: string) => cs.getPropertyValue(name).trim();
  return {
    background: v('--surface'), foreground: v('--text'), cursor: v('--accent'), cursorAccent: v('--surface'),
    selectionBackground: v('--accent-soft'),
  };
}

/**
 * The --t-log role (12px/19px mono) as xterm takes it. xterm's lineHeight multiplies the font's own
 * line box, not its size, so the factor is the role's line height over the font's normal one.
 */
function tokenFont() {
  const probe = document.createElement('span');
  probe.style.font = 'var(--t-log)';
  probe.textContent = 'W';
  document.body.appendChild(probe);
  const cs = getComputedStyle(probe);
  const size = parseFloat(cs.fontSize);
  const line = parseFloat(cs.lineHeight);
  const family = cs.fontFamily;
  probe.style.lineHeight = 'normal';
  const normal = probe.getBoundingClientRect().height || size;
  probe.remove();
  // Symbols Claude's interface draws that the mono font lacks (such as ⏵⏵ before "auto mode on"):
  // --symbols (tokens.css), tried after the --t-log families. Scrollback's text uses the same token.
  const symbols = getComputedStyle(document.documentElement).getPropertyValue('--symbols').trim();
  return { fontSize: size, lineHeight: Math.max(1, line / normal), fontFamily: `${family}, ${symbols}` };
}

/** The keys a phone keyboard lacks (owner's choice: 7 keys at 48px). Arrows follow the cursor-key mode. */
const KEYS: { label: string; name: string; icon?: LucideIcon; seq: (app: boolean) => string }[] = [
  { label: 'Esc', name: 'Escape', seq: () => '\x1b' },
  { label: 'Tab', name: 'Tab', seq: () => '\t' },
  { label: '⇧Tab', name: 'Shift Tab', seq: () => '\x1b[Z' },
  { label: '', name: 'Up', icon: ArrowUp, seq: (app) => (app ? '\x1bOA' : '\x1b[A') },
  { label: '', name: 'Down', icon: ArrowDown, seq: (app) => (app ? '\x1bOB' : '\x1b[B') },
  { label: '^C', name: 'Control C', seq: () => '\x03' },
  { label: '', name: 'Enter', icon: CornerDownLeft, seq: () => '\r' },
];

/** The gap between typing the composer's text and pressing Enter, so Claude reads them as two keystrokes, not one paste. */
const ENTER_AFTER_MS = 60;

/** How much shorter than the full page the view must be, while typing, to count as the keyboard being open. */
const KEYBOARD_MIN_PX = 150;

/** Keeps focus where it is (the composer or the terminal), so the phone keyboard stays open. */
const keepFocus = (e: Event) => e.preventDefault();

export function Terminal({ id, label, readOnly, attachable, onState }: {
  id: string; label: string; readOnly: boolean; attachable: boolean; onState: (s: TerminalState, reason?: string) => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const term = useRef<XTerm | null>(null);
  const t = useStore(theme);
  const [connected, setConnected] = useState(false);
  const [draft, setDraft] = useState('');
  const picker = useRef<HTMLInputElement>(null);
  const [uploading, setUploading] = useState(false);
  const [uploadErr, setUploadErr] = useState('');

  // One xterm and one connection per session shown.
  useEffect(() => {
    const el = box.current!;
    const x = new XTerm({ ...tokenFont(), theme: tokenTheme(), scrollback: SCROLLBACK, cursorBlink: false, allowProposedApi: true });
    const fit = new FitAddon();
    x.loadAddon(fit);
    // Emoji take two cells, as tmux lays them out (needs the proposed API above); Scrollback counts
    // with the same rules (cellwidth.ts).
    x.loadAddon(new UnicodeGraphemesAddon());
    x.open(el);
    x.textarea?.setAttribute('aria-label', label);
    term.current = x;
    const enc = new TextEncoder();
    let ws: WebSocket | null = null;
    let retry = 0;
    let gone = false;

    const sendSize = () => {
      if (ws?.readyState !== WebSocket.OPEN) return;
      ws.send(JSON.stringify({ cols: x.cols, rows: x.rows }));
      // Kept for the next session this device starts, but not the short terminal of an open keyboard.
      if (!document.body.classList.contains('kb-open')) saveTermSize(x.cols, x.rows);
    };
    const attach = () => {
      onState('connecting');
      const url = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/sessions/${encodeURIComponent(id)}/terminal`;
      ws = new WebSocket(url);
      ws.binaryType = 'arraybuffer';
      // Shown first, then sized: a hidden terminal has no size to fit. tmux redraws on attach.
      ws.onopen = () => { x.reset(); setConnected(true); onState('open'); requestAnimationFrame(() => { fit.fit(); sendSize(); }); };
      ws.onmessage = (e) => { if (e.data instanceof ArrayBuffer) x.write(new Uint8Array(e.data)); };
      ws.onclose = (e) => {
        if (gone) return;
        setConnected(false);
        if (e.code === 4000) { onState('ended'); return; }
        if (e.code === 4001) { onState('off'); return; }
        onState('retrying', e.reason);
        retry = window.setTimeout(attach, RETRY_MS);
      };
    };
    const typed = x.onData((d) => { if (ws?.readyState === WebSocket.OPEN) ws.send(enc.encode(d)); });
    const resized = x.onResize(sendSize);
    const ro = new ResizeObserver(() => fit.fit());
    ro.observe(el);
    attach();
    return () => {
      gone = true;
      clearTimeout(retry);
      ro.disconnect();
      typed.dispose();
      resized.dispose();
      ws?.close();
      x.dispose();
      term.current = null;
    };
  }, [id]);

  // Colours follow the theme: the owner's choice, and the device's setting under Auto.
  useEffect(() => {
    const apply = () => { if (term.current) term.current.options.theme = tokenTheme(); };
    apply();
    const mq = matchMedia('(prefers-color-scheme: light)');
    mq.addEventListener('change', apply);
    return () => mq.removeEventListener('change', apply);
  }, [t]);

  useEffect(() => { if (term.current) term.current.options.disableStdin = readOnly; }, [readOnly]);

  // While the phone keyboard is open the tab bar steps aside (body.kb-open), so the terminal and its
  // bar keep the room above the keyboard. The page resizes with the keyboard (interactive-widget).
  useEffect(() => {
    let full = Math.max(innerHeight, visualViewport?.height ?? 0);
    const update = () => {
      const view = visualViewport?.height ?? innerHeight;
      const a = document.activeElement;
      const typing = a instanceof HTMLInputElement || a instanceof HTMLTextAreaElement;
      if (!typing) full = Math.max(full, innerHeight, view);
      document.body.classList.toggle('kb-open', typing && full - view > KEYBOARD_MIN_PX);
    };
    addEventListener('resize', update);
    visualViewport?.addEventListener('resize', update);
    document.addEventListener('focusin', update);
    document.addEventListener('focusout', update);
    return () => {
      removeEventListener('resize', update);
      visualViewport?.removeEventListener('resize', update);
      document.removeEventListener('focusin', update);
      document.removeEventListener('focusout', update);
      document.body.classList.remove('kb-open');
    };
  }, []);

  const disabled = readOnly || !connected;
  const send = (data: string) => term.current?.input(data, true);
  const onKey = (k: (typeof KEYS)[number]) => send(k.seq(!!term.current?.modes.applicationCursorKeysMode));
  /** Insert: types the text at Claude's prompt without Enter, to add to or edit before sending. */
  const onInsert = () => {
    if (disabled || draft === '') return;
    send(draft);
    setDraft('');
  };
  /** Sends the picked file to the session's uploads folder; its path joins the draft, unsent. */
  const onPick = async () => {
    const f = picker.current?.files?.[0];
    if (picker.current) picker.current.value = '';
    if (!f) return;
    setUploading(true);
    setUploadErr('');
    try {
      const res = await fetch(`/api/sessions/${encodeURIComponent(id)}/upload?name=${encodeURIComponent(f.name)}`, {
        method: 'POST', headers: { 'Content-Type': 'application/octet-stream' }, body: f,
      });
      const body = await res.json().catch(() => ({}));
      if (!res.ok || !body.path) throw new Error(body.error || `The file could not be attached (${res.status}).`);
      setDraft((d) => `${d}${d === '' || d.endsWith(' ') ? '' : ' '}${body.path} `);
    } catch (e) {
      setUploadErr(e instanceof TypeError ? 'The file could not be attached: the Host did not answer.' : (e as Error).message);
    } finally {
      setUploading(false);
    }
  };
  const onSubmit = (e: Event) => {
    e.preventDefault();
    if (disabled || draft === '') return;
    send(draft);
    setDraft('');
    setTimeout(() => send('\r'), ENTER_AFTER_MS);
  };

  return (
    <>
      <Section><div class="term" ref={box} /></Section>
      <div class="termbar">
        <div class="keys" role="group" aria-label="Terminal keys">
          {KEYS.map((k) => (
            <button type="button" class="key" key={k.name} aria-label={k.name} disabled={disabled}
              onPointerDown={keepFocus} onMouseDown={keepFocus} onClick={() => onKey(k)}>
              {k.icon ? <Icon of={k.icon} /> : k.label}
            </button>
          ))}
        </div>
        <form class="compose" onSubmit={onSubmit}>
          {attachable && (
            <>
              <input ref={picker} type="file" hidden onChange={onPick} />
              <button type="button" class="iconbtn" aria-label={uploading ? 'Attaching' : 'Attach a file'} aria-busy={uploading}
                disabled={disabled || uploading} onPointerDown={keepFocus} onMouseDown={keepFocus}
                onClick={() => { setUploadErr(''); picker.current?.click(); }}>
                {uploading ? <span class="spin" aria-hidden="true" /> : <Icon of={Paperclip} />}
              </button>
            </>
          )}
          <label class="sr" for={`compose-${id}`}>Message Claude</label>
          <input id={`compose-${id}`} class="field" type="text" value={draft} placeholder="Message Claude" enterkeyhint="send"
            autocomplete="off" disabled={disabled} onInput={(e) => setDraft(e.currentTarget.value)} />
          <button type="button" class="btn" disabled={disabled || draft === ''}
            onPointerDown={keepFocus} onMouseDown={keepFocus} onClick={onInsert}>Insert</button>
          <button type="submit" class="btn btn-primary" disabled={disabled || draft === ''}
            onPointerDown={keepFocus} onMouseDown={keepFocus}>Send</button>
        </form>
        {uploadErr && <FieldError reason={uploadErr} />}
      </div>
    </>
  );
}
