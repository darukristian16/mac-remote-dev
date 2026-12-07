/**
 * A live terminal (xterm.js) joined to one Claude session's tmux session over a WebSocket: binary
 * messages carry the terminal's bytes both ways, a text message {"cols","rows"} says the terminal's
 * size. Colours and type come from the tokens (DESIGN.md), read again when the theme changes. The
 * server closes with 4000 when the session ended; any other close is retried.
 */
import { useEffect, useRef } from 'preact/hooks';
import { Terminal as XTerm } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import { theme } from '../theme';
import { useStore } from '../store';

export type TerminalState = 'connecting' | 'open' | 'ended' | 'retrying';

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
  return { fontSize: size, lineHeight: Math.max(1, line / normal), fontFamily: family };
}

export function Terminal({ id, label, readOnly, onState }: {
  id: string; label: string; readOnly: boolean; onState: (s: TerminalState, reason?: string) => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const term = useRef<XTerm | null>(null);
  const t = useStore(theme);

  // One xterm and one connection per session shown.
  useEffect(() => {
    const el = box.current!;
    const x = new XTerm({ ...tokenFont(), theme: tokenTheme(), scrollback: SCROLLBACK, cursorBlink: false, allowProposedApi: false });
    const fit = new FitAddon();
    x.loadAddon(fit);
    x.open(el);
    x.textarea?.setAttribute('aria-label', label);
    term.current = x;
    const enc = new TextEncoder();
    let ws: WebSocket | null = null;
    let retry = 0;
    let gone = false;

    const sendSize = () => {
      if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ cols: x.cols, rows: x.rows }));
    };
    const attach = () => {
      onState('connecting');
      const url = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/sessions/${encodeURIComponent(id)}/terminal`;
      ws = new WebSocket(url);
      ws.binaryType = 'arraybuffer';
      // Shown first, then sized: a hidden terminal has no size to fit. tmux redraws on attach.
      ws.onopen = () => { x.reset(); onState('open'); requestAnimationFrame(() => { fit.fit(); sendSize(); }); };
      ws.onmessage = (e) => { if (e.data instanceof ArrayBuffer) x.write(new Uint8Array(e.data)); };
      ws.onclose = (e) => {
        if (gone) return;
        if (e.code === 4000) { onState('ended'); return; }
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

  return <div class="term" ref={box} />;
}
