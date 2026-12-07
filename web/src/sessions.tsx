/**
 * Claude sessions (ADR 0006): each is the real `claude` in a tmux session on the Host. A Project's
 * sessions, the sheets that start and end one, and the Terminal screen that shows one.
 */
import { useEffect, useRef, useState } from 'preact/hooks';
import { Plus, SquareTerminal } from 'lucide-preact';
import { AppBar } from './ui/AppBar';
import { Icon } from './ui/Icon';
import { Empty, Page, Section } from './ui/Page';
import { FieldError } from './ui/Field';
import { Sheet } from './ui/Sheet';
import { SkeletonRows } from './ui/SkeletonRows';
import { StatusLabel } from './ui/StatusShape';
import { Terminal, type TerminalState } from './ui/Terminal';
import { useHostReachable } from './ui/UnreachableBanner';
import { ApiError, get, link, post, sessionsChanged } from './api';
import { closeSheet, openSheet, push } from './nav';
import { projectList, type Project } from './projects';
import { Store, useStore } from './store';

export interface Session { id: string; project: string; worktree?: string; started: string; tmux: string }
interface SessionList { sessions: Session[]; session?: Session }

/** The last list the Host sent; kept while the Host is unreachable. */
export const sessionList = new Store<Session[] | null>(null);
const loadError = new Store<string>('');

async function loadSessions() {
  try {
    sessionList.set((await get<SessionList>('/api/sessions')).sessions);
    loadError.set('');
  } catch (e) {
    loadError.set(reasonOf(e));
  }
}

/** Reads the list when a screen opens, when the Host comes back, and when the Host says it changed. */
export function useSessions(): Session[] | null {
  const list = useStore(sessionList);
  const l = useStore(link);
  const changed = useStore(sessionsChanged);
  useEffect(() => { if (l === 'online') void loadSessions(); }, [l, changed]);
  return list;
}

function reasonOf(e: unknown): string {
  return e instanceof ApiError || e instanceof Error ? e.message : String(e);
}

const clock = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' });

/**
 * What a session is called: its worktree, or when it started and the start of its id, so two started
 * in the same minute differ (and the id matches its tmux session, cs-<id>).
 */
export function sessionName(x: Session): string {
  return x.worktree ? x.worktree : `Started ${clock.format(new Date(x.started))} · ${x.id.slice(0, 4)}`;
}

function projectOf(x: Session): Project | undefined {
  const l = projectList.value;
  return l?.projects.find((p) => p.id === x.project) ?? l?.hidden.find((p) => p.id === x.project);
}

// ---- a Project's sessions ------------------------------------------------------------------------
function SessionRow({ x }: { x: Session }) {
  const online = useHostReachable();
  const name = sessionName(x);
  return (
    <div class="row">
      <button type="button" class="row-main" onClick={() => push({ s: 'session', id: x.id })}>
        <span class="row-lead"><Icon of={SquareTerminal} /></span>
        <span class="row-text">
          <span class="row-title ellip">{name}</span>
          <span class="row-meta"><StatusLabel status="running" word="Running" /></span>
        </span>
      </button>
      <span class="row-trail">
        <button type="button" class="btn" onClick={() => openSheet({ s: 'endSession', id: x.id })} disabled={!online}
          aria-label={`End ${name}`}>
          End
        </button>
      </span>
    </div>
  );
}

/** The Project screen's sessions: one row each, or a line saying there are none. */
export function ProjectSessions({ p }: { p: Project }) {
  const list = useSessions();
  const err = useStore(loadError);
  const mine = list?.filter((x) => x.project === p.id) ?? [];
  if (!list) return err ? <Section title="Claude sessions"><p class="card">{err}</p></Section> : <SkeletonRows rows={1} />;
  return (
    <Section title="Claude sessions">
      {mine.length === 0 ? <div class="card"><p class="meta">No sessions running. Start one with New session.</p></div>
        : <div class="list">{mine.map((x) => <SessionRow key={x.id} x={x} />)}</div>}
    </Section>
  );
}

/** The Project screen's bottom bar. */
export function NewSessionAction({ p }: { p: Project }) {
  const online = useHostReachable();
  return (
    <button type="button" class="btn btn-primary" onClick={() => openSheet({ s: 'newSession', path: p.id })} disabled={!online}>
      <Icon of={Plus} />New session
    </button>
  );
}

// ---- sheets --------------------------------------------------------------------------------------
const WHERE: { worktree: boolean; label: string }[] = [{ worktree: false, label: 'This folder' }, { worktree: true, label: 'A new worktree' }];

export function NewSessionSheet({ open, path }: { open: boolean; path: string }) {
  const online = useHostReachable();
  const list = useStore(projectList);
  const p = list?.projects.find((x) => x.id === path) ?? list?.hidden.find((x) => x.id === path);
  const [worktree, setWorktree] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  useEffect(() => { if (open) { setWorktree(false); setErr(''); setBusy(false); } }, [open]);

  const onSubmit = async (e: Event) => {
    e.preventDefault();
    if (busy || !online) return;
    setBusy(true); setErr('');
    try {
      const r = await post<SessionList>('/api/sessions', { path, worktree });
      sessionList.set(r.sessions);
      // push closes the sheet in the same step; closeSheet first would go back after the push.
      if (r.session) push({ s: 'session', id: r.session.id });
      else closeSheet();
    } catch (x) {
      setErr(reasonOf(x));
    } finally {
      setBusy(false);
    }
  };
  const note = !p?.git ? 'A new worktree needs a git repo; this folder is not one.'
    : worktree ? 'Claude works in its own git worktree, so parallel sessions do not collide.'
    : 'Claude works in this folder.';
  return (
    <Sheet title="New Claude session" open={open}>
      <form class="sheet-form" onSubmit={onSubmit}>
        <div class="field-wrap">
          <span class="field-label" id="where-label">Start in</span>
          <div class="seg" role="group" aria-labelledby="where-label">
            {WHERE.map((c) => (
              <button type="button" key={c.label} aria-pressed={worktree === c.worktree} onClick={() => setWorktree(c.worktree)}
                disabled={busy || (c.worktree && !p?.git)}>
                {c.label}
              </button>
            ))}
          </div>
          <p class="meta">{note}</p>
        </div>
        {err && <FieldError reason={err} />}
        <button type="submit" class="btn btn-primary btn-block" disabled={!online || busy} aria-busy={busy}>
          {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Starting</span></> : 'Start'}
        </button>
      </form>
    </Sheet>
  );
}

export function EndSessionSheet({ open, id }: { open: boolean; id: string }) {
  const online = useHostReachable();
  const x = useStore(sessionList)?.find((s) => s.id === id);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  useEffect(() => { if (open) { setErr(''); setBusy(false); } }, [open]);

  const onEnd = async () => {
    setBusy(true); setErr('');
    try {
      sessionList.set((await post<SessionList>('/api/sessions/end', { id })).sessions);
      closeSheet();
    } catch (e) {
      setErr(reasonOf(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet title="End this session?" open={open}>
      <p class="meta">
        Claude is asked to exit, then its tmux session is closed. The conversation is kept on the Host.
        {x && ` (${sessionName(x)})`}
      </p>
      {err && <FieldError reason={err} />}
      <button type="button" class="btn btn-danger btn-block" onClick={onEnd} disabled={!online || busy} aria-busy={busy}>
        {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Ending</span></> : 'End session'}
      </button>
    </Sheet>
  );
}

// ---- the Terminal screen -------------------------------------------------------------------------
export function SessionScreen({ id }: { id: string }) {
  const list = useSessions();
  const online = useHostReachable();
  const err = useStore(loadError);
  const [state, setState] = useState<TerminalState>('connecting');
  const [why, setWhy] = useState('');
  const onState = (s: TerminalState, reason?: string) => { setState(s); setWhy(reason ?? ''); };
  // The session as last seen, so an ended one keeps its Project's name in the app bar.
  const last = useRef<Session | undefined>(undefined);
  const x = list?.find((s) => s.id === id);
  if (x) last.current = x;
  const p = last.current && projectOf(last.current);
  const ended = state === 'ended' || (list && !x);

  if (ended) {
    return (
      <Page bar={<AppBar pushed title={p?.name ?? 'Claude session'} />}>
        <Empty icon={SquareTerminal} title="This session has ended"
          body="Claude exited or its tmux session was closed. Start a new one from its Project." />
      </Page>
    );
  }
  if (!x) {
    return (
      <Page bar={<AppBar pushed title="Claude session" />}>
        {err ? <Section><p class="card">{err}</p></Section> : <SkeletonRows rows={3} />}
      </Page>
    );
  }
  const sub = (p?.path ?? x.project) + (x.worktree ? ` · ${x.worktree}` : '');
  return (
    <Page bar={<AppBar pushed title={p?.name ?? x.project} sub={sub} />}>
      {state === 'connecting' && <SkeletonRows rows={3} />}
      {state === 'retrying' && (
        <Section><p class="card">{`Lost the connection to this session${why ? ` (${why})` : ''}. Reconnecting…`}</p></Section>
      )}
      <div class="term-fill" hidden={state !== 'open'}>
        <Section>
          <Terminal id={x.id} label={`Claude session in ${p?.name ?? x.project}`} readOnly={!online} onState={onState} />
        </Section>
      </div>
    </Page>
  );
}
