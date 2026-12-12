/**
 * Allow or Deny a command a Claude session waits to run: the block under its row, and the sheet that
 * confirms Allow. Every answer names the prompt it was made for, so a tap never answers another one.
 */
import { useEffect, useRef, useState } from 'preact/hooks';
import { FieldError } from './ui/Field';
import { Sheet, useResetOnReopen } from './ui/Sheet';
import { useHostReachable } from './ui/UnreachableBanner';
import { post } from './api';
import { closeSheet, openSheet } from './nav';
import { layoutMoved, reasonOf, sessionList, type Session } from './sessions';
import { Store, useStore } from './store';

/** A permission prompt the owner can answer; its id is new for every prompt. */
export interface Ask { id: string; command: string; folder: string }
type Decision = 'allow' | 'deny';

const GONE = 'That prompt was already answered or timed out.';
/** How long a button that just appeared or moved stays disabled, so a tap meant for another does not reach it. */
const SETTLE_MS = 500;

/** False for SETTLE_MS from the first render, and again from the render in which key changes. */
function useSettled(key: string): boolean {
  // Counted, not compared: a key that comes back (a sheet closed and opened again) is new too.
  const turn = useRef({ key, n: 0 });
  if (turn.current.key !== key) turn.current = { key, n: turn.current.n + 1 };
  const { n } = turn.current;
  const [settled, setSettled] = useState(-1);
  useEffect(() => {
    const t = setTimeout(() => setSettled(n), SETTLE_MS);
    return () => clearTimeout(t);
  }, [n]);
  return settled === n;
}

/** The answer on its way, or why it was refused: of the prompt `ask`. */
interface Sending { ask: string; busy?: Decision; err?: string }
/** By session id, outside the row: an answered or dropped prompt moves the row to another group. */
const sending = new Store<Record<string, Sending | undefined>>({});
const keep = (id: string, s?: Sending) => sending.update((all) => ({ ...all, [id]: s }));

export interface Answer {
  /** The prompt that busy or err is about. */
  ask?: string;
  busy?: Decision;
  err?: string;
  /** Sends the decision; false if it was refused, and err says why. */
  run: (ask: string, decision: Decision) => Promise<boolean>;
  /** Drops the reason of an earlier refusal. */
  clear: () => void;
}

export function useAnswer(sessionId: string): Answer {
  const s = useStore(sending)[sessionId];
  const run = async (ask: string, decision: Decision) => {
    keep(sessionId, { ask, busy: decision });
    try {
      sessionList.set((await post<{ sessions: Session[] }>('/api/sessions/answer', { id: sessionId, ask, decision })).sessions);
      keep(sessionId);
      return true;
    } catch (e) {
      // If the session already waits on another prompt, why this one was refused no longer matters.
      const waits = sessionList.value?.find((s) => s.id === sessionId)?.ask?.id;
      keep(sessionId, waits && waits !== ask ? undefined : { ask, err: reasonOf(e) });
      return false;
    }
  };
  const clear = () => { if (!sending.value[sessionId]?.busy) keep(sessionId); };
  return { ...s, run, clear };
}

/**
 * Where the command would run, and the whole command: what the owner is asked to approve. Each line
 * of the command is a block of its own, so a line that wraps (it hangs) is told from a new one.
 */
function Command({ ask }: { ask: Ask }) {
  const lines = ask.command.split('\n');
  return (
    <div class="ask-what">
      <p class="meta">Asks to run in <span class="ask-folder">{ask.folder}</span>:</p>
      <pre class="cmd">
        {lines.map((line, i) => <span class="cmd-line" key={i}>{i < lines.length - 1 ? `${line}\n` : line}</span>)}
      </pre>
    </div>
  );
}

/** Under a session's row while it waits: the command, then Deny (one tap) and Allow (asks first). */
export function AskBlock({ x, title, answer }: { x: Session & { ask: Ask }; title: string; answer: Answer }) {
  const online = useHostReachable();
  const id = x.ask.id;
  const settled = useSettled(`${id} ${useStore(layoutMoved)}`);
  useEffect(() => {
    // A new prompt: the reason an earlier one was refused no longer applies.
    if (answer.ask !== id) answer.clear();
  }, [id]);
  const off = !online || !!answer.busy || !settled;
  const button = (decision: Decision, word: string, doing: string, onClick: () => void) => {
    const busy = answer.busy === decision;
    return (
      <button type="button" class="btn" onClick={onClick} disabled={off} aria-busy={busy}
        aria-label={`${busy ? doing : word} ${title}`}>
        {busy ? <span class="spin" aria-hidden="true" /> : word}
      </button>
    );
  };
  return (
    <div class="ask">
      <Command ask={x.ask} />
      <div class="ask-actions">
        {button('deny', 'Deny', 'Denying', () => void answer.run(id, 'deny'))}
        {button('allow', 'Allow', 'Allowing', () => openSheet({ s: 'allow', id: x.id, ask: id }))}
      </div>
    </div>
  );
}

/**
 * Confirms Allow for one prompt, the one it was opened for. If that prompt is gone it says so and
 * allows nothing, even when the session already waits on another.
 */
export function AllowSheet({ open, id, ask }: { open: boolean; id: string; ask: string }) {
  const online = useHostReachable();
  const now = useStore(sessionList)?.find((s) => s.id === id)?.ask;
  const waiting = now?.id === ask ? now : undefined;
  // The prompt as last seen, so the sheet goes on showing it after it is gone.
  const last = useRef<Ask | undefined>(undefined);
  if (waiting) last.current = waiting;
  const shown = last.current?.id === ask ? last.current : undefined;
  const answer = useAnswer(id);
  // Set from the tap on: our own answer takes the prompt off the list, which is not "gone".
  const [sent, setSent] = useState(false);
  useResetOnReopen(open, () => { setSent(false); answer.clear(); });
  // A second tap of a double tap on the row's Allow lands on a button that is not live yet.
  const settled = useSettled(`${open} ${ask}`);

  const onAllow = async () => {
    setSent(true);
    if (await answer.run(ask, 'allow')) closeSheet();
    else setSent(false);
  };
  const reason = !waiting && !sent ? GONE : answer.ask === ask ? answer.err : undefined;
  const busy = !!answer.busy;
  return (
    <Sheet title="Allow this command?" open={open}>
      {shown && <Command ask={shown} />}
      {reason && <FieldError reason={reason} />}
      <button type="button" class="btn btn-primary btn-block" onClick={() => void onAllow()}
        disabled={!online || busy || !waiting || !settled} aria-busy={busy}>
        {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Allowing</span></> : 'Allow'}
      </button>
    </Sheet>
  );
}
