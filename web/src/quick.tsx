/**
 * Quick commands: the commands the owner saved for a Project, one tap to run, and the runs of them.
 * A run is shown on its own screen with its output as it is written; the recent ones are listed on
 * the Project's screen with how each ended.
 */
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { ArrowDown, Pencil, Play, Plus, RotateCw, ShieldAlert, Square, Zap } from 'lucide-preact';
import { ApiError, get, link, post, runsChanged } from './api';
import { closeSheet, openSheet, push } from './nav';
import { projectList, type Project } from './projects';
import { reasonOf, useMinuteTick } from './sessions';
import { Store, useStore } from './store';
import { AppBar } from './ui/AppBar';
import { FieldError, TextField } from './ui/Field';
import { Icon } from './ui/Icon';
import { Empty, Page, Section } from './ui/Page';
import { Sheet } from './ui/Sheet';
import { SkeletonRows } from './ui/SkeletonRows';
import { StatusLabel, type Status } from './ui/StatusShape';
import { ago } from './ui/time';
import { hideToast, showToast } from './ui/Toast';
import { useHostReachable } from './ui/UnreachableBanner';

export interface QuickCommand { id: string; name: string; command: string; confirm?: boolean }
export interface Run {
  id: string; project: string; command_id: string; name: string; command: string;
  started: string; ended?: string; state: 'running' | 'done' | 'failed' | 'stopped' | 'interrupted'; exit: number; outcome: string;
}

// ---- state ---------------------------------------------------------------------------------------
/** Each Project's Quick commands, by Project id. */
const commands = new Store<Record<string, QuickCommand[]>>({});
/** The recent runs, newest first. */
export const runList = new Store<Run[] | null>(null);
const loadError = new Store('');

async function loadCommands(project: string) {
  try {
    const r = await get<{ commands: QuickCommand[] }>(`/api/quick?project=${encodeURIComponent(project)}`);
    commands.update((c) => ({ ...c, [project]: r.commands }));
  } catch { /* the banner says the Host is unreachable; a gone Project says so itself */ }
}

export async function loadRuns() {
  try {
    runList.set((await get<{ runs: Run[] }>('/api/runs')).runs);
    loadError.set('');
  } catch (e) {
    loadError.set(reasonOf(e));
  }
}

/** The runs, read again when the Host says one started or ended. */
export function useRuns(): Run[] | null {
  const l = useStore(link);
  const changed = useStore(runsChanged);
  useEffect(() => { if (l === 'online') void loadRuns(); }, [l, changed]);
  return useStore(runList);
}

function upsert(r: Run) {
  runList.update((l) => [r, ...(l ?? []).filter((x) => x.id !== r.id)].sort((a, b) => b.started.localeCompare(a.started)));
}

/** One run: from the list, or read once when a tapped notification opens a run the list has not got yet. */
function useRun(id: string): Run | null | undefined {
  const list = useRuns();
  const [gone, setGone] = useState(false);
  const there = list?.find((r) => r.id === id);
  useEffect(() => {
    if (list && !there) get<Run>(`/api/runs/${id}`).then(upsert, () => setGone(true));
  }, [list, there, id]);
  return there ?? (gone ? undefined : null);
}

/** Starts a run and opens its screen. A reason it could not start is thrown. */
async function startRun(project: string, command: string, confirmed: boolean) {
  const r = await post<Run>('/api/runs', { project, command, confirmed });
  upsert(r);
  push({ s: 'run', id: r.id }); // closes an open sheet in the same step
}

// ---- how a run is said ---------------------------------------------------------------------------
const SHAPE: Record<Run['state'], Status> = { running: 'running', done: 'running', failed: 'failed', stopped: 'stopped', interrupted: 'attention' };

export function RunState({ r }: { r: Run }) {
  if (r.state === 'running') return <span class="status-label"><span class="spin spin-sm" aria-hidden="true" /><span>Running</span></span>;
  return <StatusLabel status={SHAPE[r.state]} word={r.outcome} />;
}

export const since = (iso: string) => ago(Date.now() - Date.parse(iso));

// ---- on the Project's screen ---------------------------------------------------------------------
export function QuickCommands({ p }: { p: Project }) {
  const online = useHostReachable();
  const all = useStore(commands);
  const runs = useRuns();
  const [editing, setEditing] = useState(false);
  const [err, setErr] = useState('');
  const [starting, setStarting] = useState('');
  const l = useStore(link);
  const list = all[p.id];
  useEffect(() => { if (l === 'online') void loadCommands(p.id); }, [p.id, l]);
  useEffect(() => { if (list?.length === 0) setEditing(false); }, [list?.length]);

  const go = async (c: QuickCommand) => {
    setErr('');
    const going = runs?.find((r) => r.command_id === c.id && r.state === 'running');
    if (going) { push({ s: 'run', id: going.id }); return; }
    if (c.confirm) { openSheet({ s: 'confirmRun', project: p.id, command: c.id }); return; }
    setStarting(c.id);
    try { await startRun(p.id, c.id, false); } catch (e) { setErr(reasonOf(e)); } finally { setStarting(''); }
  };

  return (
    <Section title="Quick commands" action={(
      <span class="section-actions">
        {!!list?.length && (
          <button type="button" class="btn" onClick={() => setEditing(!editing)} aria-pressed={editing} disabled={!online}>
            {editing ? 'Done' : 'Edit'}
          </button>
        )}
        <button type="button" class="btn" onClick={() => openSheet({ s: 'quick', project: p.id })} disabled={!online} aria-label="Add a Quick command">
          <Icon of={Plus} />Add
        </button>
      </span>
    )}>
      {err && <FieldError reason={err} />}
      {!list ? <SkeletonRows rows={1} />
        : list.length === 0 ? <div class="card"><p class="meta">Save a command you run often, and run it from here with one tap. It runs in this folder with your login shell.</p></div>
        : (
          <div class="qgrid">
            {list.map((c) => {
              const going = runs?.some((r) => r.command_id === c.id && r.state === 'running');
              return (
                <button type="button" key={c.id} class={`qbtn${c.confirm ? ' confirm' : ''}`} disabled={!online || starting === c.id}
                  aria-busy={starting === c.id || going || undefined}
                  onClick={() => (editing ? openSheet({ s: 'quick', project: p.id, id: c.id }) : void go(c))}>
                  <span class="q-name">
                    {going ? <span class="spin spin-sm" aria-hidden="true" /> : <Icon of={editing ? Pencil : c.confirm ? ShieldAlert : Zap} />}
                    <span class="ellip">{c.name}</span>
                  </span>
                  <span class="mono meta ellip">{going ? 'Running' : editing ? 'Edit' : c.command}</span>
                  {c.confirm && !editing && <span class="sr">Asks before running</span>}
                </button>
              );
            })}
          </div>
        )}
    </Section>
  );
}

export function RecentRuns({ p }: { p: Project }) {
  const runs = useRuns();
  useMinuteTick();
  const mine = runs?.filter((r) => r.project === p.id) ?? [];
  if (mine.length === 0) return null;
  return (
    <Section title="Recent runs">
      <div class="list">
        {mine.map((r) => (
          <div class="row" key={r.id}>
            <button type="button" class="row-main" onClick={() => push({ s: 'run', id: r.id })}>
              <span class="row-text">
                <span class="row-title">{r.name}</span>
                <span class="row-meta"><RunState r={r} /> · {since(r.ended ?? r.started)}</span>
              </span>
            </button>
          </div>
        ))}
      </div>
    </Section>
  );
}

// ---- a run ---------------------------------------------------------------------------------------
export function RunScreen({ id }: { id: string }) {
  const r = useRun(id);
  const online = useHostReachable();
  const projects = useStore(projectList);
  const err = useStore(loadError);
  const [busy, setBusy] = useState(false);
  const [why, setWhy] = useState('');
  useMinuteTick();
  if (!r) {
    return (
      <Page bar={<AppBar pushed title="Run" />}>
        {r === null ? (err ? <Section><p class="card">{err}</p></Section> : <SkeletonRows rows={2} />)
          : <Empty icon={Zap} title="This run is gone" body="Only the most recent runs are kept. Go Back to see what is there now." />}
      </Page>
    );
  }
  const project = projects?.projects.find((x) => x.id === r.project) ?? projects?.hidden.find((x) => x.id === r.project);
  const saved = commands.value[r.project]?.find((c) => c.id === r.command_id);
  const running = r.state === 'running';

  const again = async () => {
    setBusy(true); setWhy('');
    try {
      if (!commands.value[r.project]) await loadCommands(r.project);
      const c = commands.value[r.project]?.find((x) => x.id === r.command_id);
      if (!c) { setWhy('This Quick command was deleted, so it cannot run again.'); return; }
      if (c.confirm) openSheet({ s: 'confirmRun', project: r.project, command: c.id });
      else await startRun(r.project, c.id, false).then(() => undefined, (e) => setWhy(reasonOf(e)));
    } finally { setBusy(false); }
  };

  return (
    <Page bar={<AppBar pushed title={r.name} sub={project?.name ?? r.project} actions={<span class="pill"><RunState r={r} /></span>} />}
      action={running ? (
        <button type="button" class="btn btn-block" onClick={() => openSheet({ s: 'stopRun', id: r.id })} disabled={!online}>
          <Icon of={Square} />Stop
        </button>
      ) : (
        <button type="button" class="btn btn-primary btn-block" onClick={again} disabled={!online || busy} aria-busy={busy}>
          {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Starting</span></> : <><Icon of={RotateCw} />Run again</>}
        </button>
      )}>
      <Section>
        <div class="card">
          <pre class="cmd">{r.command}</pre>
          <p class="meta">
            {running ? `Started ${since(r.started)}. You can leave this screen; when it ends you are told.`
              : `${r.outcome} · ${since(r.ended ?? r.started)}`}
          </p>
          {why && <FieldError reason={why} />}
          {saved && saved.command !== r.command && <p class="meta">The saved command has changed since this run.</p>}
        </div>
      </Section>
      <Output id={r.id} running={running} />
    </Page>
  );
}

/** Lines kept on the page; older ones go, or a chatty command would fill the Phone. */
const KEEP = 3000;

/**
 * What the command printed, as it is written. The Host sends text with colours and cursor moves
 * removed, and a lone carriage return where the command redrew its line (a progress bar): the
 * newest text replaces the line then. It is only ever shown as text.
 */
function Output({ id, running }: { id: string; running: boolean }) {
  const [lines, setLines] = useState<string[] | null>(null);
  const [cur, setCur] = useState('');
  const [err, setErr] = useState('');
  const [away, setAway] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  const top = useRef(0);
  const state = useRef({ done: [] as string[], cur: '' });

  useEffect(() => {
    state.current = { done: [], cur: '' };
    setLines(null); setCur(''); setErr('');
    const es = new EventSource(`/api/runs/${encodeURIComponent(id)}/output`);
    es.addEventListener('text', (e) => {
      const { text } = JSON.parse((e as MessageEvent).data) as { text: string };
      const s = state.current;
      const parts = text.split('\n');
      parts.forEach((part, i) => {
        s.cur = part.includes('\r') ? part.slice(part.lastIndexOf('\r') + 1) : s.cur + part;
        if (i < parts.length - 1) { s.done.push(s.cur); s.cur = ''; }
      });
      if (s.done.length > KEEP * 2) s.done = s.done.slice(-KEEP);
      setLines(s.done.slice(-KEEP)); setCur(s.cur);
    });
    es.addEventListener('end', () => { es.close(); setLines((l) => l ?? []); });
    es.addEventListener('fail', (e) => { es.close(); setErr((JSON.parse((e as MessageEvent).data) as { error: string }).error); });
    es.onopen = () => setLines((l) => l ?? []);
    es.onerror = () => { if (es.readyState === EventSource.CLOSED) setErr('The output could not be opened.'); };
    return () => es.close();
  }, [id]);

  const toEnd = () => { const el = box.current; if (el) el.scrollTop = el.scrollHeight; };
  useLayoutEffect(() => { if (follow.current) toEnd(); }, [lines, cur]);
  const onScroll = () => {
    const el = box.current!;
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 8) { follow.current = true; setAway(false); }
    else if (el.scrollTop < top.current - 1) { follow.current = false; setAway(true); }
    top.current = el.scrollTop;
  };

  return (
    <Section title="Output" action={<span class="meta">{!running ? 'Ended' : away ? 'Scrolled up' : 'Following'}</span>}>
      {err && <FieldError reason={err} />}
      {lines === null ? (!err && <SkeletonRows rows={3} />) : (
        <div class="logs">
          <div class="logs-box" ref={box} onScroll={onScroll} tabIndex={0} role="log" aria-label="Output" aria-live="off">
            {lines.length === 0 && !cur ? <p class="meta">{running ? 'Nothing printed yet.' : 'It printed nothing.'}</p>
              : <>{lines.map((l, i) => <div key={i}>{l || ' '}</div>)}{cur && <div>{cur}</div>}</>}
          </div>
          {away && (
            <button type="button" class="btn btn-primary logs-live" onClick={() => { follow.current = true; setAway(false); toEnd(); }}>
              <Icon of={ArrowDown} />Live
            </button>
          )}
        </div>
      )}
    </Section>
  );
}

// ---- sheets --------------------------------------------------------------------------------------
const ASK = [{ confirm: false, label: 'Run at once' }, { confirm: true, label: 'Ask first' }];

export function QuickSheet({ open, project, id }: { open: boolean; project: string; id?: string }) {
  const online = useHostReachable();
  const saved = useStore(commands)[project]?.find((c) => c.id === id);
  // Mounted afresh at each open (main.tsx), so these start as what the sheet was opened for.
  const [name, setName] = useState(saved?.name ?? '');
  const [command, setCommand] = useState(saved?.command ?? '');
  const [confirm, setConfirm] = useState(!!saved?.confirm);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  const onSubmit = async (e: Event) => {
    e.preventDefault();
    if (busy || !online) return;
    setBusy(true); setErr('');
    try {
      const r = await post<{ commands: QuickCommand[] }>('/api/quick', { project, id, name, command, confirm });
      commands.update((c) => ({ ...c, [project]: r.commands }));
      closeSheet();
    } catch (x) {
      setErr(reasonOf(x));
    } finally {
      setBusy(false);
    }
  };
  const onDelete = async () => {
    if (!id || busy) return;
    setBusy(true); setErr('');
    try {
      const r = await post<{ commands: QuickCommand[]; deleted: QuickCommand }>('/api/quick/delete', { project, id });
      commands.update((c) => ({ ...c, [project]: r.commands }));
      closeSheet();
      hideToast();
      const gone = r.deleted;
      showToast({
        message: `Deleted ${gone.name}`,
        action: {
          label: 'Undo',
          run: () => void post<{ commands: QuickCommand[] }>('/api/quick', { project, ...gone })
            .then((u) => commands.update((c) => ({ ...c, [project]: u.commands })), (x) => showToast({ message: reasonOf(x) })),
        },
      });
    } catch (x) {
      setErr(reasonOf(x));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet title={id ? 'Edit Quick command' : 'New Quick command'} open={open}>
      <form class="sheet-form" onSubmit={onSubmit}>
        <TextField id="quick-name" label="Name" value={name} onInput={setName} enterkeyhint="next" />
        <TextField id="quick-command" label="Command" value={command} onInput={setCommand} mono enterkeyhint="done"
          hint="Runs in the Project's folder, with your login shell." />
        <div class="field-wrap">
          <span class="field-label" id="quick-ask-label">When tapped</span>
          <div class="seg" role="group" aria-labelledby="quick-ask-label">
            {ASK.map((a) => (
              <button type="button" key={a.label} aria-pressed={confirm === a.confirm} onClick={() => setConfirm(a.confirm)} disabled={busy}>{a.label}</button>
            ))}
          </div>
          <p class="meta">{confirm ? 'It asks first, showing the command. Use it for one that is hard to take back.' : 'It runs at once.'}</p>
        </div>
        {err && <FieldError reason={err} />}
        <button type="submit" class="btn btn-primary btn-block" disabled={!online || busy || !name.trim() || !command.trim()} aria-busy={busy}>
          {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Saving</span></> : 'Save'}
        </button>
        {id && <button type="button" class="btn btn-danger btn-block" onClick={onDelete} disabled={!online || busy}>Delete</button>}
      </form>
    </Sheet>
  );
}

export function ConfirmRunSheet({ open, project, command }: { open: boolean; project: string; command: string }) {
  const online = useHostReachable();
  const c = useStore(commands)[project]?.find((x) => x.id === command);
  const p = useStore(projectList)?.projects.find((x) => x.id === project);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  // What is shown is what the Host has now, not what this page saw earlier (it may have been edited
  // from another device): the sheet starts afresh at each open, so this runs once, and Run waits for it.
  const [fresh, setFresh] = useState(false);
  useEffect(() => { void loadCommands(project).then(() => setFresh(true)); }, [project]);

  const onRun = async () => {
    setBusy(true); setErr('');
    try { await startRun(project, command, true); } catch (x) { setErr(reasonOf(x)); } finally { setBusy(false); }
  };
  return (
    <Sheet title={c ? `Run “${c.name}”?` : 'Run this Quick command?'} open={open}>
      {c && <pre class="cmd">{c.command}</pre>}
      <p class="meta">In {p?.path ?? 'this Project'}. This Quick command is marked “ask first”.</p>
      {err && <FieldError reason={err} />}
      <button type="button" class="btn btn-primary btn-block" onClick={onRun} disabled={!online || busy || !c || !fresh} aria-busy={busy}>
        {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Starting</span></> : <><Icon of={Play} />Run{c ? ` ${c.name}` : ''}</>}
      </button>
    </Sheet>
  );
}

export function StopRunSheet({ open, id }: { open: boolean; id: string }) {
  const online = useHostReachable();
  const r = useStore(runList)?.find((x) => x.id === id);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const onStop = async () => {
    setBusy(true); setErr('');
    try { upsert(await post<Run>(`/api/runs/${id}/stop`, {})); closeSheet(); } catch (x) {
      // It ended while this was open: nothing is left to stop.
      if (x instanceof ApiError && x.status === 409) { void loadRuns(); closeSheet(); } else setErr(reasonOf(x));
    } finally { setBusy(false); }
  };
  return (
    <Sheet title="Stop this run?" open={open}>
      <p class="meta">{r ? `${r.name} is ended where it is. ` : ''}What it already did stays done; the output so far is kept.</p>
      {err && <FieldError reason={err} />}
      <button type="button" class="btn btn-danger btn-block" onClick={onStop} disabled={!online || busy} aria-busy={busy}>
        {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Stopping</span></> : 'Stop'}
      </button>
    </Sheet>
  );
}
