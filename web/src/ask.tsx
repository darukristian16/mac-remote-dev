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
import { reasonOf, sessionList, type Session } from './sessions';
import { Store, useStore } from './store';

/** A permission prompt the owner can answer; its id is new for every prompt. */
export interface Ask { id: string; command: string; folder: string }
type Decision = 'allow' | 'deny';

const GONE = 'That prompt was already answered or timed out.';
/** How long new buttons stay disabled, so a row that moves under the thumb is not answered by accident. */
const SETTLE_MS = 500;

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
      keep(sessionId, { ask, err: reasonOf(e) });
      return false;
    }
  };
  const clear = () => { if (!sending.value[sessionId]?.busy) keep(sessionId); };
  return { ...s, run, clear };
}

/** Where the command would run, and the whole command: what the owner is asked to approve. */
function Command({ ask }: { ask: Ask }) {
  return (
    <div class="ask-what">
      <p class="meta">Asks to run in <span class="ask-folder">{ask.folder}</span>:</p>
      <pre class="cmd">{ask.command}</pre>
    </div>
  );
}

/** Under a session's row while it waits: the command, then Deny (one tap) and Allow (asks first). */
export function AskBlock({ x, title, answer }: { x: Session & { ask: Ask }; title: string; answer: Answer }) {
  const online = useHostReachable();
  const id = x.ask.id;
  const [settled, setSettled] = useState('');
  useEffect(() => {
    // A new prompt: the reason an earlier one was refused no longer applies.
    if (answer.ask !== id) answer.clear();
    const t = setTimeout(() => setSettled(id), SETTLE_MS);
    return () => clearTimeout(t);
  }, [id]);
  const off = !online || !!answer.busy || settled !== id;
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
        disabled={!online || busy || !waiting} aria-busy={busy}>
        {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Allowing</span></> : 'Allow'}
      </button>
    </Sheet>
  );
}
