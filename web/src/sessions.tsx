/**
 * Claude sessions (ADR 0006): each is the real `claude` in a tmux session on the Host. The Sessions
 * board, a Project's sessions, the sheets that start and end one, and the Terminal screen that shows
 * one. Session status comes from Claude Code hooks, for sessions started anywhere on the Host.
 */
import { Fragment, type ComponentChildren, type JSX } from 'preact';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { ChevronDown, ChevronRight, ChevronUp, Plus, Power, RotateCcw, ScrollText, SquareTerminal } from 'lucide-preact';
import { AppBar } from './ui/AppBar';
import { Icon } from './ui/Icon';
import { Empty, Page, Section } from './ui/Page';
import { FieldError, SearchField } from './ui/Field';
import { Sheet, useResetOnReopen } from './ui/Sheet';
import { SkeletonRows } from './ui/SkeletonRows';
import { StatusLabel, type Status } from './ui/StatusShape';
import { ago, clock, when } from './ui/time';
import { Terminal, type TerminalState } from './ui/Terminal';
import { useHostReachable } from './ui/UnreachableBanner';
import { ApiError, get, link, post, sessionsChanged } from './api';
import { closeSheet, current, nav, openSheet, push, replace } from './nav';
import { loadProjects, projectList, type Project } from './projects';
import { Store, useStore } from './store';
import { lastTermSize } from './termsize';
import { AskBlock, useAnswer, type Ask } from './ask';
import { cells, pieces } from './cellwidth';

export type SessionStatus = 'working' | 'needs_you' | 'done' | 'failed' | 'ended';

export interface Session {
  id: string; project: string; worktree?: string; started: string;
  /** Set while a session the Console started runs. */
  tmux?: string;
  /** Started by the Console (else in Ghostty, Termius…). */
  owned: boolean;
  status: SessionStatus;
  /** Claude's permission mode. */
  mode?: string;
  /** What it is doing, waits on, or last said: one line. */
  detail?: string;
  changed: string;
  /** The command it waits to run, while the owner can answer from here. */
  ask?: Ask;
  /** Set for a session in the owner's own tmux that can open as a Terminal screen. */
  openable?: boolean;
  /** Why a session the Console did not start cannot open. */
  why?: string;
  /** For one of those that /clear ended: the row of the session it started in the same pane. */
  next?: string;
}
interface SessionList { sessions: Session[]; session?: Session }

/** The last list the Host sent; kept while the Host is unreachable. */
export const sessionList = new Store<Session[] | null>(null);
const loadError = new Store<string>('');

/** Newest first: the order of the rows in a group of the board. */
const newest = (a: Session, b: Session) => Date.parse(b.changed) - Date.parse(a.changed);

/**
 * Counts the times answer buttons may have moved under the thumb: a running session came or went,
 * the rows under Needs you changed or changed places, or the unreachable banner left when the Host
 * came back. Subscribed here, before any screen, so the render that moves a button is also the one
 * that disables it.
 */
export const layoutMoved = new Store(0);
const moved = () => layoutMoved.update((n) => n + 1);
let rows = '';
sessionList.subscribe((list) => {
  const live = (list ?? []).filter(running);
  const needs = live.filter((x) => x.status === 'needs_you').sort(newest);
  // Every running row, in the order a Project's screen lists them; then Needs you in the board's.
  // A line that comes or goes under a row (why it cannot open) moves the ones below it.
  const now = [live.map((x) => `${x.id} ${x.why ?? ''}`), needs.map((x) => `${x.id} ${x.ask?.id ?? ''} ${x.openable ?? ''}`)].join(';');
  if (now !== rows) { rows = now; moved(); }
});
let was = link.value;
link.subscribe((l) => {
  if (l === 'online' && was !== 'online') moved();
  was = l;
});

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

export function reasonOf(e: unknown): string {
  return e instanceof ApiError || e instanceof Error ? e.message : String(e);
}

/**
 * What a session is called: its worktree, or when it started and the start of its id, so two started
 * in the same minute differ (and the id matches its tmux session, cs-<id>).
 */
export function sessionName(x: Session): string {
  return x.worktree ? x.worktree : `Started ${clock.format(new Date(x.started))} · ${x.id.slice(0, 4)}`;
}

/** Session status as a shape and a word (DESIGN.md: Status; Working and Done are both Running). */
export const STATUS: Record<SessionStatus, { shape: Status; word: string }> = {
  needs_you: { shape: 'attention', word: 'Needs you' },
  working: { shape: 'running', word: 'Working' },
  done: { shape: 'running', word: 'Done' },
  failed: { shape: 'failed', word: 'Failed' },
  ended: { shape: 'stopped', word: 'Ended' },
};

/** The board's order of groups: Needs you first, Ended last. */
const GROUPS: SessionStatus[] = ['needs_you', 'working', 'done', 'failed', 'ended'];

/** Claude's permission modes in the words its own status line uses. */
const MODES: Record<string, string> = {
  default: 'Manual', plan: 'Plan', acceptEdits: 'Accept edits', auto: 'Auto', dontAsk: "Don't ask", bypassPermissions: 'Bypass permissions',
};

export const running = (x: Session) => x.status !== 'ended';
/**
 * A row opens the Terminal screen for a running session the Console started, or for one in the owner's
 * own tmux that the Host says can open.
 */
export const opens = (x: Session) => running(x) && (x.owned ? !!x.tmux : !!x.openable);

export function projectOf(x: Session): Project | undefined {
  const l = projectList.value;
  return l?.projects.find((p) => p.id === x.project) ?? l?.hidden.find((p) => p.id === x.project);
}

// ---- a session's row: on the board and on its Project's screen -------------------------------------
/** Re-renders every 30 s, so the rows' ages stay true. */
export function useMinuteTick() {
  const [, tick] = useState(0);
  useEffect(() => { const t = setInterval(() => tick((n) => n + 1), 30_000); return () => clearInterval(t); }, []);
}

/**
 * One session: its title, Session status with mode and age, and what it is doing or last said. A row
 * that opens (see opens) leads to the Terminal screen; only a session the Console started can be ended.
 * While it waits to run a command, the command shows under it with Deny and Allow.
 */
function SessionRow({ x, title }: { x: Session; title: string }) {
  const online = useHostReachable();
  // An ended session of a Project (listed or hidden) can be resumed. Not one /clear ended while the
  // session it started runs: Claude is still in that pane.
  const followed = !!useStore(sessionList)?.some((s) => s.id === x.next && running(s));
  const resumable = x.status === 'ended' && !followed && !!projectOf(x);
  const r = useResume(x.project, x.id);
  const answer = useAnswer(x.id);
  const waits = x.ask ? { ...x, ask: x.ask } : undefined;
  // Inside a button (a row that opens) the text is phrasing content; otherwise a div, as on Hidden projects.
  const Text = opens(x) ? 'span' : 'div';
  const st = STATUS[x.status] ?? STATUS.done;
  // The shape pulses once when the status changes while on screen.
  const prev = useRef(x.status);
  const pulse = prev.current !== x.status;
  useEffect(() => { prev.current = x.status; }, [x.status]);
  const meta = [MODES[x.mode ?? ''] ?? x.mode, ago(Date.now() - Date.parse(x.changed))].filter(Boolean).join(' · ');
  const body = (
    <>
      <span class="row-lead"><Icon of={SquareTerminal} /></span>
      <Text class="row-text">
        <span class="row-title ellip">{title}</span>
        <span class="row-meta"><StatusLabel status={st.shape} word={meta ? `${st.word} · ${meta}` : st.word} pulse={pulse} key={x.status} /></span>
        {/* While the command shows below, Claude's one-line description of it does not. */}
        {x.detail && !x.ask && <span class="row-meta ellip">{x.detail}</span>}
        {!x.owned && running(x) && x.why ? <span class="row-meta">{x.why}</span>
          : x.status === 'needs_you' && !x.owned && !x.ask && !x.openable && <span class="row-meta">Answer in the terminal on the Host.</span>}
        {r.err && <FieldError reason={r.err} />}
      </Text>
    </>
  );
  return (
    <div class="row">
      {opens(x)
        ? (
          <button type="button" class="row-main" onClick={() => push({ s: 'session', id: x.id })}>
            {body}
            {/* With no End beside it, a chevron says the row opens. */}
            {!x.owned && <Icon of={ChevronRight} class="row-chev" />}
          </button>
        )
        : <div class="row-main">{body}</div>}
      {x.owned && opens(x) && (
        <span class="row-trail">
          <button type="button" class="btn" onClick={() => openSheet({ s: 'endSession', id: x.id })} disabled={!online}
            aria-label={`End ${title}`}>
            End
          </button>
        </span>
      )}
      {resumable && <span class="row-trail"><ResumeButton r={r} title={title} online={online} /></span>}
      {/* Not in the row's text, which is a button on a row that opens. */}
      {answer.err && (!x.ask || x.ask.id === answer.ask) && <div class="ask-err"><FieldError reason={answer.err} /></div>}
      {waits && <AskBlock x={waits} title={title} answer={answer} />}
    </div>
  );
}

// ---- Resume -----------------------------------------------------------------------------------------
interface Resume { busy: boolean; err: string; run: () => Promise<void> }

/**
 * Resumes a past session of the Project at path and opens its Terminal screen (or runs opened, on the
 * screen that is already its own); or keeps the reason it could not.
 */
function useResume(path: string, id: string, opened?: () => void): Resume {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const run = async () => {
    setBusy(true); setErr('');
    try {
      const r = await post<SessionList>('/api/sessions/resume', { path, id, ...lastTermSize() });
      sessionList.set(r.sessions);
      setBusy(false);
      if (r.session) (opened ?? (() => push({ s: 'session', id: r.session!.id })))();
    } catch (e) {
      setErr(reasonOf(e)); setBusy(false);
    }
  };
  return { busy, err, run };
}

/** A row's Resume: like Show on Hidden projects, the word gives way to a spinner while it runs. */
function ResumeButton({ r, title, online }: { r: Resume; title: string; online: boolean }) {
  return (
    <button type="button" class="btn" onClick={() => void r.run()} disabled={!online || r.busy} aria-busy={r.busy}
      aria-label={r.busy ? `Resuming ${title}` : `Resume ${title}`}>
      {r.busy ? <span class="spin" aria-hidden="true" /> : 'Resume'}
    </button>
  );
}

// ---- past sessions, on the Project screen ---------------------------------------------------------
export interface Past { id: string; worktree?: string; started: string; changed: string; prompt: string }

/** How many past sessions show before Show all. */
const PAST_SHOWN = 10;

/** One past session: its first prompt, when it started, and Resume. */
function PastSessionRow({ p, x }: { p: Project; x: Past }) {
  const online = useHostReachable();
  const r = useResume(p.id, x.id);
  return (
    <div class="row">
      <div class="row-main">
        <span class="row-lead"><Icon of={SquareTerminal} /></span>
        <div class="row-text">
          <span class="row-title ellip">{x.prompt}</span>
          <span class="row-meta ellip">{when(new Date(x.started))}{x.worktree ? ` · ${x.worktree}` : ''}</span>
          {r.err && <FieldError reason={r.err} />}
        </div>
      </div>
      <span class="row-trail"><ResumeButton r={r} title={x.prompt} online={online} /></span>
    </div>
  );
}

/** The Project screen's past Claude sessions, newest first, read from Claude Code's transcripts on the Host. */
export function PastSessions({ p }: { p: Project }) {
  const [past, setPast] = useState<Past[] | null>(null);
  const [err, setErr] = useState('');
  const [all, setAll] = useState(false);
  const listRef = useRef<HTMLDivElement>(null);
  // Show all goes away when pressed: focus moves to the first row it showed, not to the page.
  useEffect(() => { if (all) listRef.current?.querySelectorAll<HTMLElement>('.row-trail .btn')[PAST_SHOWN]?.focus(); }, [all]);
  const l = useStore(link);
  const changed = useStore(sessionsChanged);
  useEffect(() => {
    if (l !== 'online') return;
    let live = true;
    get<{ past: Past[] }>(`/api/projects/past?path=${encodeURIComponent(p.id)}`)
      .then((r) => { if (live) { setPast(r.past); setErr(''); } })
      .catch((e) => { if (live) setErr(reasonOf(e)); });
    return () => { live = false; };
  }, [p.id, l, changed]);
  if (!past) return err ? <Section title="Past sessions"><p class="card">{err}</p></Section> : <SkeletonRows rows={1} />;
  const shown = all ? past : past.slice(0, PAST_SHOWN);
  return (
    <Section title="Past sessions">
      {past.length === 0 ? <div class="card"><p class="meta">No past sessions.</p></div> : (
        <div class="stack">
          <div class="list" ref={listRef}>{shown.map((x) => <PastSessionRow key={x.id} p={p} x={x} />)}</div>
          {shown.length < past.length && (
            <button type="button" class="btn btn-block" onClick={() => setAll(true)}>Show all ({past.length})</button>
          )}
        </div>
      )}
    </Section>
  );
}

/** The Project screen's sessions that are running: one row each, or a line saying there are none. */
export function ProjectSessions({ p }: { p: Project }) {
  const list = useSessions();
  const err = useStore(loadError);
  useMinuteTick();
  const mine = list?.filter((x) => x.project === p.id && running(x)) ?? [];
  if (!list) return err ? <Section title="Claude sessions"><p class="card">{err}</p></Section> : <SkeletonRows rows={1} />;
  return (
    <Section title="Claude sessions">
      {mine.length === 0 ? <div class="card"><p class="meta">No sessions running. Start one with New session.</p></div>
        : <div class="list">{mine.map((x) => <SessionRow key={x.id} x={x} title={sessionName(x)} />)}</div>}
    </Section>
  );
}

// ---- the Sessions board ---------------------------------------------------------------------------
/** A session's Project, by name; a folder that is no Project, by its last part. */
function projectName(x: Session): string {
  return projectOf(x)?.name ?? x.project.split('/').filter(Boolean).pop() ?? x.project;
}

/** A board row's title: its Project and when it started, so rows of one Project can be told apart (unless started in the same minute). */
function boardName(x: Session): string {
  return `${projectName(x)} · ${clock.format(new Date(x.started))}`;
}

/** The Sessions tab: every Claude session on the Host, grouped by Session status, Needs you first. */
export function SessionsBoard() {
  const list = useSessions();
  const err = useStore(loadError);
  useStore(projectList); // names follow the Projects list
  useMinuteTick();
  const bar = <AppBar title="Sessions" />;
  if (!list) {
    return <Page bar={bar}>{err ? <Section><p class="card">{err}</p></Section> : <SkeletonRows />}</Page>;
  }
  if (list.length === 0) {
    return (
      <Page bar={bar}>
        <Empty icon={SquareTerminal} title="No Claude sessions"
          body="Sessions started here, in Ghostty or in Termius appear here, with what each is doing." />
      </Page>
    );
  }
  return (
    <Page bar={bar}>
      {GROUPS.map((g) => {
        const xs = list.filter((x) => x.status === g).sort(newest);
        return xs.length > 0 && (
          <Section key={g} title={STATUS[g].word}>
            <div class="list">{xs.map((x) => <SessionRow key={x.id} x={x} title={boardName(x)} />)}</div>
          </Section>
        );
      })}
    </Page>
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
  useResetOnReopen(open, () => { setWorktree(false); setErr(''); setBusy(false); });

  const onSubmit = async (e: Event) => {
    e.preventDefault();
    if (busy || !online) return;
    setBusy(true); setErr('');
    try {
      const r = await post<SessionList>('/api/sessions', { path, worktree, ...lastTermSize() });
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
  useResetOnReopen(open, () => { setErr(''); setBusy(false); });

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
export function SessionScreen({ id, seen = [] }: { id: string; seen?: string[] }) {
  const list = useSessions();
  const online = useHostReachable();
  const err = useStore(loadError);
  const [state, setState] = useState<TerminalState>('connecting');
  const [why, setWhy] = useState('');
  const onState = (s: TerminalState, reason?: string) => { setState(s); setWhy(reason ?? ''); };
  // Its folder and name come from the Projects list, which a tapped notification has not loaded yet.
  useStore(projectList);
  useEffect(() => { if (!projectList.value) void loadProjects(); }, []);
  // The session as last seen, so an ended one keeps its Project's name in the app bar.
  const last = useRef<Session | undefined>(undefined);
  const row = list?.find((s) => s.id === id);
  // A running row in the owner's tmux shows the screen even before the Host says it can open: the
  // Host decides at the attach, and a row /clear just started is not checked yet.
  const shows = !!row && (opens(row) || (!row.owned && running(row)));
  if (shows) last.current = row;
  // Such a session keeps its view while the row it was opened from ends or goes: while connected only
  // the Host's close says it ended. Not connected, its row decides, since the Host refuses an ended one
  // with no close the page can read.
  const x = shows ? row : last.current?.owned === false && state === 'open' ? last.current : undefined;
  const p = last.current && projectOf(last.current);
  const ended = state === 'ended' || (list && !x);
  // /clear started the next session in the same pane: this screen becomes that one's. Each session
  // once, so no list can send it round in circles.
  const followed = row?.owned === false ? row.next : undefined;
  const next = followed && followed !== id && !seen.includes(followed) ? followed : undefined;
  useEffect(() => {
    const s = current(nav.value);
    if (next && s.s === 'session' && s.id === id) replace({ s: 'session', id: next, seen: [...seen, id] });
  }, [next]);
  // The Console's own sessions are in Projects; one from elsewhere may not be.
  const name = (s: Session) => (s.owned ? projectOf(s)?.name : projectName(s));
  // Its row on the board, Ended: the same Resume as there, here on the screen that says it ended.
  const gone = list?.find((s) => s.id === id && s.status === 'ended' && projectOf(s));
  const r = useResume(gone?.project ?? '', id, () => setState('connecting'));

  // Console off closed a session in the owner's own tmux: Claude runs on there.
  if (state === 'off') {
    return (
      <Page bar={<AppBar pushed title={(last.current && name(last.current)) ?? 'Claude session'} />}>
        <Empty icon={Power} title="The Console turned off"
          body="Claude is still running in your own tmux on the Host. Open it from Sessions once the Console is on again." />
      </Page>
    );
  }
  if (next) return <Page bar={<AppBar pushed title="Claude session" />}><SkeletonRows rows={3} /></Page>;
  if (ended) {
    // A row that was never shown (the screen followed a session that had ended) still names its own.
    const seen = last.current ?? (row?.owned === false ? row : undefined);
    return (
      <Page bar={<AppBar pushed title={(seen && name(seen)) ?? 'Claude session'} />}>
        <Empty icon={SquareTerminal} title="This session has ended"
          body={`Claude exited or its tmux session was closed. ${gone ? 'Resume it, or start' : 'Start'} a new one from its Project.`}>
          {gone && (
            <>
              <button type="button" class="btn" onClick={() => void r.run()} disabled={!online || r.busy} aria-busy={r.busy}>
                {r.busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Resuming</span></> : <><Icon of={RotateCcw} />Resume this session</>}
              </button>
              {r.err && <FieldError reason={r.err} />}
            </>
          )}
        </Empty>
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
  // The Host's reason, else why the row says it cannot open.
  const lost = why || row?.why;
  return (
    <Page bar={<AppBar pushed title={name(x) ?? x.project} sub={sub} actions={x.owned && (
      <button type="button" class="iconbtn" aria-label="Scrollback" onClick={() => push({ s: 'scrollback', id: x.id })}>
        <Icon of={ScrollText} size="bar" />
      </button>
    )} />}>
      {state === 'connecting' && <SkeletonRows rows={3} />}
      {state === 'retrying' && (
        <Section><p class="card">{`Lost the connection to this session${lost ? ` (${lost})` : ''}. Reconnecting…`}</p></Section>
      )}
      <div class="term-fill" hidden={state !== 'open'}>
        <Terminal id={x.id} label={`Claude session in ${name(x) ?? x.project}`} readOnly={!online} attachable={x.owned} onState={onState} />
      </div>
    </Page>
  );
}

// ---- Scrollback: the session's history as text --------------------------------------------------

/** Where each match of q starts in text, ignoring case. */
function matches(text: string, q: string): number[] {
  if (q === '') return [];
  const t = text.toLowerCase(), n = q.toLowerCase(), out: number[] = [];
  for (let i = t.indexOf(n); i >= 0; i = t.indexOf(n, i + n.length)) out.push(i);
  return out;
}

const NON_ASCII = /[^\x00-\x7e]/u;
/** The spacing recorded for a cluster of code points that take no cell of their own (a control, a filler): drawn as nothing, as xterm draws it. */
const NO_CELL = NaN;
const segmenter = typeof Intl !== 'undefined' && 'Segmenter' in Intl ? new Intl.Segmenter(undefined, { granularity: 'grapheme' }) : null;

/**
 * s as the pieces that are drawn as one: a character with its marks, an emoji with its skin tone or
 * joined to others. Without Intl.Segmenter, as the terminal joins them.
 */
function clusters(s: string): string[] {
  return segmenter ? Array.from(segmenter.segment(s), (x) => x.segment) : pieces(s);
}

type Cells = { base: number; each: Map<string, number> };

/**
 * The spacing that puts a terminal's text in the terminal's own cells. xterm's cell is the canvas's
 * width of "W" (CharSizeService), and it spaces every row to it (DomRenderer); on a phone the page
 * draws Plex Mono wider than that, so a full row wrapped here. And a character from a fallback font
 * (⏺ from the symbol font, ─ from the device's own) is wider or narrower than a cell; xterm evens
 * each to its cells, and so does this. base is the spacing for every character, each the spacing for
 * the clusters that differ, measured once in a hidden copy of the text box after the fonts have
 * loaded. A cluster's cells are counted as the terminal counts them (cellwidth.ts) and it is spaced
 * as one: an emoji is two cells, with its skin tone or the others joined to it.
 */
async function cellSpacing(text: string, room: number, cols: number): Promise<Cells> {
  const each = new Map<string, number>();
  // The clusters with a character that is not ASCII, each once; the rest of the text is the font's own.
  const chars = new Set<string>();
  for (const line of text.split('\n')) {
    if (NON_ASCII.test(line)) for (const c of clusters(line)) if (NON_ASCII.test(c)) chars.add(c);
  }
  const box = document.createElement('pre');
  box.className = 'prose log';
  box.setAttribute('aria-hidden', 'true');
  box.style.cssText = 'position: absolute; top: 0; left: 0; visibility: hidden; white-space: pre';
  document.body.appendChild(box);
  try {
    const cs = getComputedStyle(box);
    const font = `${cs.fontSize} ${cs.fontFamily}`;
    await document.fonts.load(font, 'W' + [...chars].join(''));
    // A character's advance as drawn, with a spacing after it: measured, not added up, since a
    // device may round the glyph and the spacing (a phone draws at whole device pixels).
    const width = (c: string, spacing = 0) => {
      const e = box.appendChild(document.createElement('span'));
      e.style.letterSpacing = `${spacing}px`;
      e.textContent = c.repeat(10);
      const w = e.getBoundingClientRect().width / 10;
      e.remove();
      return w;
    };
    // The spacing that draws c in exactly `target`, or just under it: never wider, so a full row fits.
    const fit = (c: string, target: number) => {
      let d = target - width(c);
      for (let i = 0; i < 3; i++) {
        const over = width(c, d) - target;
        if (Math.abs(over) < 0.001) break;
        d -= over;
      }
      for (let i = 0; i < 20 && width(c, d) > target + 0.001; i++) d -= 0.05;
      return d;
    };
    const ctx = new OffscreenCanvas(1, 1).getContext('2d')!;
    ctx.font = font;
    // xterm rounds a row of n cells to a whole pixel (DomRenderer); rounding down here keeps a full
    // row no wider than the terminal's. n is the pane's own columns: on a phone xterm can fit one
    // more than the font's width allows (its last cell overflowing by a fraction of a pixel), so a
    // full row of them gets the room's share, or it would wrap here.
    const raw = ctx.measureText('W').width;
    const n = cols > 0 ? cols : Math.max(1, Math.floor(room / raw));
    // One device pixel spare: a row that fills the room exactly can still wrap on layout's rounding.
    const cell = Math.min(Math.floor(raw * n) / n, Math.floor(((room - 1 / devicePixelRatio) / n) * 1000) / 1000);
    const base = fit('W', cell);
    for (const c of chars) {
      const n = cells(c);
      if (n === 0) { each.set(c, NO_CELL); continue; }
      const d = fit(c, n * cell);
      if (Math.abs(d - base) > 0.01) each.set(c, d);
    }
    return { base, each };
  } finally {
    box.remove();
  }
}

/**
 * s with each run of clusters that take the same spacing in a span that adds it. A cluster is
 * spaced as one (an emoji joined to others is one glyph).
 */
function evened(s: string, spacing: Map<string, number>): ComponentChildren {
  if (!spacing.size || !NON_ASCII.test(s)) return s;
  const out: ComponentChildren[] = [];
  let plain = '', run = '', d = 0;
  const endRun = () => {
    if (run) out.push(<span style={{ letterSpacing: `${d}px` }}>{run}</span>);
    run = '';
  };
  for (const c of clusters(s)) {
    const v = spacing.get(c);
    if (v === undefined) {
      endRun();
      plain += c;
      continue;
    }
    if (plain) out.push(plain);
    plain = '';
    if (Number.isNaN(v)) {
      endRun();
      out.push(<span style={{ fontSize: 0, letterSpacing: 0 }}>{c}</span>);
      continue;
    }
    if (v !== d) endRun();
    run += c;
    d = v;
  }
  endRun();
  if (plain) out.push(plain);
  return out;
}

/** One line of the text, evened; its own component, so an unchanged line is not drawn again. */
function Line({ s, spacing }: { s: string; spacing: Map<string, number> }) {
  return <>{evened(s, spacing)}</>;
}

/**
 * A Console session's pane history as plain text, read once when the screen opens, so it can be read
 * and searched at the Phone's width. It opens at the newest line; finding starts at the newest match.
 */
export function ScrollbackScreen({ id }: { id: string }) {
  const list = useSessions();
  useStore(projectList); // the Project's name once the list arrives, not its path
  useEffect(() => { if (!projectList.value) void loadProjects(); }, []);
  const x = list?.find((s) => s.id === id);
  const p = x && projectOf(x);
  const [text, setText] = useState<string | null>(null);
  const cols = useRef(0);
  const [err, setErr] = useState('');
  const [q, setQ] = useState('');
  const [at, setAt] = useState(0);
  const [cells, setCells] = useState<Cells>({ base: 0, each: new Map() });
  const spacing = cells.each;
  const current = useRef<HTMLElement>(null);
  const box = useRef<HTMLPreElement>(null);
  const moved = useRef(false); // the person has scrolled or searched: the page no longer follows the end

  useEffect(() => {
    get<{ text: string; cols: number }>(`/api/sessions/${encodeURIComponent(id)}/scrollback`).then(
      (r) => { cols.current = r.cols; setText(r.text); }, (e: Error) => setErr(e.message));
  }, [id]);
  useEffect(() => {
    const el = box.current;
    if (text === null || !el) return;
    const cs = getComputedStyle(el);
    const room = el.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    cellSpacing(text, room, cols.current).then(setCells, () => {});
  }, [text]);
  // Opens at the newest line: the page's own bottom, which the tab bar's room is part of. Evening the
  // cells can rewrap the rows a moment later: it stays there unless the person has moved since.
  useEffect(() => {
    const stop = () => { moved.current = true; };
    // pointerdown: a drag of the page's scrollbar fires no wheel, touch or key event, only this.
    const on = ['pointerdown', 'touchstart', 'wheel', 'keydown'] as const;
    on.forEach((e) => addEventListener(e, stop, { passive: true }));
    return () => on.forEach((e) => removeEventListener(e, stop));
  }, []);
  useEffect(() => {
    if (text !== null && !moved.current) scrollTo(0, document.documentElement.scrollHeight);
  }, [text, spacing]);

  // The text's lines, evened once; finding redraws only the lines with a match (a match is in one line).
  const lines = useMemo(() => {
    if (text === null) return [];
    const out: { from: number; s: string; el: JSX.Element }[] = [];
    let from = 0;
    text.split('\n').forEach((l, i, all) => {
      const s = i < all.length - 1 ? l + '\n' : l;
      out.push({ from, s, el: <Line key={i} s={s} spacing={spacing} /> });
      from += s.length;
    });
    return out;
  }, [text, spacing]);
  const found = useMemo(() => (text === null ? [] : matches(text, q)), [text, q]);

  useEffect(() => setAt(found.length - 1), [q, text]);
  useEffect(() => current.current?.scrollIntoView({ block: 'center' }), [q, at, text, spacing]);
  const step = (d: number) => setAt((i) => (i + d + found.length) % found.length);

  let body = null;
  if (text !== null) {
    const rows = lines.map((l) => l.el);
    let k = 0;
    lines.forEach((l, n) => {
      const end = l.from + l.s.length;
      if (k >= found.length || found[k] >= end) return;
      const parts = [];
      let from = l.from;
      for (; k < found.length && found[k] < end; k++) {
        const i = found[k];
        parts.push(evened(text.slice(from, i), spacing));
        parts.push(<mark aria-current={k === at ? 'true' : undefined} ref={k === at ? current : undefined}>{evened(text.slice(i, i + q.length), spacing)}</mark>);
        from = i + q.length;
      }
      parts.push(evened(text.slice(from, end), spacing));
      rows[n] = <Fragment key={n}>{parts}</Fragment>;
    });
    body = <pre ref={box} class="prose log" style={{ letterSpacing: `${cells.base}px` }}>{rows}</pre>;
  }

  return (
    <Page bar={<AppBar pushed title="Scrollback" sub={p?.name ?? x?.project} />}>
      {err ? <Section><p class="card">{err}</p></Section>
        : text === null ? <SkeletonRows rows={4} />
        : <>
            <Section>
              <div class="find">
                <SearchField label="Find in scrollback" value={q} onInput={(v) => { moved.current = true; setQ(v); }} />
                {q !== '' && <span class="meta find-count" aria-live="polite">{found.length ? `${at + 1} of ${found.length}` : 'No matches'}</span>}
                <button type="button" class="iconbtn" aria-label="Previous match" disabled={!found.length} onClick={() => step(-1)}>
                  <Icon of={ChevronUp} />
                </button>
                <button type="button" class="iconbtn" aria-label="Next match" disabled={!found.length} onClick={() => step(1)}>
                  <Icon of={ChevronDown} />
                </button>
              </div>
            </Section>
            <Section>{body}</Section>
          </>}
    </Page>
  );
}
