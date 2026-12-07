/**
 * Projects: every repo in ~/dev/projects, plus folders the owner added, minus hidden ones. The list,
 * a Project's screen with its Remote Control, the hidden Projects and the sheet that adds a folder.
 */
import { useEffect, useRef, useState } from 'preact/hooks';
import { ExternalLink, EyeOff, Folder, FolderGit2, Plus, Radio, Search } from 'lucide-preact';
import { AppBar } from './ui/AppBar';
import { Icon } from './ui/Icon';
import { Empty, NavRow, Page, Section } from './ui/Page';
import { FieldError, SearchField, TextField } from './ui/Field';
import { Sheet } from './ui/Sheet';
import { SkeletonRows } from './ui/SkeletonRows';
import { StatusLabel, type Status } from './ui/StatusShape';
import { Switch } from './ui/Switch';
import { useHostReachable } from './ui/UnreachableBanner';
import { ApiError, get, link, post, projectsChanged } from './api';
import { back, closeSheet, openSheet, push } from './nav';
import { Store, useStore } from './store';

export type RCState = 'stopped' | 'starting' | 'running' | 'failed';
export type Spawn = 'same-dir' | 'worktree';
export interface RemoteControl { state: RCState; reason?: string; url?: string }
export interface Project { id: string; name: string; path: string; added: boolean; git: boolean; spawn: Spawn; rc: RemoteControl }
export interface ProjectList { projects: Project[]; hidden: Project[] }

/** The last list the Host sent; kept while the Host is unreachable. */
export const projectList = new Store<ProjectList | null>(null);
const loadError = new Store<string>('');
/** The search, kept while the owner opens a Project and comes back. */
const query = new Store<string>('');

export async function loadProjects() {
  try {
    projectList.set(await get<ProjectList>('/api/projects'));
    loadError.set('');
  } catch (e) {
    loadError.set((e as Error).message);
  }
}

/** Sends one change; the reply is the new list. Throws the Host's reason. */
async function change(path: '/api/projects' | '/api/projects/hide' | '/api/projects/show', target: string) {
  projectList.set(await post<ProjectList>(path, { path: target }));
}

/** The search rule; internal/projects applies the same one to ?q=. */
function matches(p: Project, q: string): boolean {
  const n = q.trim().toLowerCase();
  return n === '' || p.name.toLowerCase().includes(n);
}

/** Reads the list when a screen opens, when the Host comes back, and when the Host says it changed. */
function useProjects(): ProjectList | null {
  const list = useStore(projectList);
  const l = useStore(link);
  const changed = useStore(projectsChanged);
  useEffect(() => { if (l === 'online') void loadProjects(); }, [l, changed]);
  return list;
}

// ---- Remote Control -----------------------------------------------------------------------------
const RC_SHOWN: Record<RCState, { status: Status; word: string }> = {
  running: { status: 'running', word: 'Remote Control on' },
  starting: { status: 'stopped', word: 'Starting' },
  stopped: { status: 'stopped', word: 'Off' },
  failed: { status: 'failed', word: 'Failed' },
};

/** The Remote Control status, its shape pulsing once when it changes while on screen. */
function RCStatus({ rc }: { rc: RemoteControl }) {
  const first = useRef(rc.state);
  const changed = useRef(false);
  if (rc.state !== first.current) changed.current = true;
  const { status, word } = RC_SHOWN[rc.state];
  return <StatusLabel key={rc.state} status={status} word={word} pulse={changed.current} />;
}

/** Requests under way and their refusals, by Project: the row, the card and the bottom bar share them. */
const rcBusy = new Store<Record<string, boolean>>({});
const rcError = new Store<Record<string, string>>({});

/** Starting or stopping one Project's Remote Control: busy while the Host answers, and its refusal. */
function useRemoteControl(p: Project) {
  const online = useHostReachable();
  const busy = !!useStore(rcBusy)[p.id];
  const err = useStore(rcError)[p.id] ?? '';
  const on = p.rc.state === 'running' || p.rc.state === 'starting';
  const set = async (want: boolean) => {
    rcBusy.update((m) => ({ ...m, [p.id]: true }));
    rcError.update((m) => ({ ...m, [p.id]: '' }));
    try {
      projectList.set(await post<ProjectList>(want ? '/api/remote-control/start' : '/api/remote-control/stop', { path: p.id }));
    } catch (e) {
      const reason = reasonOf(e);
      rcError.update((m) => ({ ...m, [p.id]: reason }));
    } finally {
      rcBusy.update((m) => ({ ...m, [p.id]: false }));
    }
  };
  return { on, busy: busy || p.rc.state === 'starting', disabled: !online || busy, err, set };
}

function reasonOf(e: unknown): string {
  return e instanceof ApiError || e instanceof Error ? e.message : String(e);
}

function ProjectRow({ p }: { p: Project }) {
  const rc = useRemoteControl(p);
  return (
    <div class="row">
      <button type="button" class="row-main" onClick={() => push({ s: 'project', id: p.id })}>
        <span class="row-lead"><Icon of={p.added ? Folder : FolderGit2} /></span>
        <span class="row-text">
          <span class="row-title ellip">{p.name}</span>
          <span class="row-meta"><RCStatus rc={p.rc} /></span>
          {rc.err && <FieldError reason={rc.err} />}
        </span>
      </button>
      <span class="row-trail">
        <Switch on={rc.on} busy={rc.busy} disabled={rc.disabled} label={`Remote Control for ${p.name}`} onChange={rc.set} />
      </span>
    </div>
  );
}

function AddButton({ block }: { block?: boolean }) {
  return (
    <button type="button" class={`btn${block ? ' btn-block' : ''}`} onClick={() => openSheet({ s: 'addProject' })}>
      <Icon of={Plus} />Add a folder as a Project
    </button>
  );
}

// ---- the list -----------------------------------------------------------------------------------
export function Projects() {
  const list = useProjects();
  const err = useStore(loadError);
  const q = useStore(query);
  const bar = <AppBar title="Projects" />;

  if (!list) {
    return <Page bar={bar}>{err ? <Section><p class="card">{err}</p></Section> : <SkeletonRows />}</Page>;
  }
  const shown = list.projects.filter((p) => matches(p, q));
  return (
    <Page bar={bar}>
      {list.projects.length > 0 && (
        <Section><SearchField label="Find a Project" value={q} onInput={(v) => query.set(v)} /></Section>
      )}
      {list.projects.length === 0 ? (
        <Empty icon={FolderGit2} title="No Projects yet"
          body="Repos in ~/dev/projects appear here on their own. Any other folder under ~ can be added.">
          <AddButton />
        </Empty>
      ) : shown.length === 0 ? (
        <Empty icon={Search} title={`No Project matches “${q.trim()}”`}
          body="Any folder under ~ can be a Project: add it as one.">
          <AddButton />
        </Empty>
      ) : (
        <>
          <Section title="All projects">
            <div class="list">{shown.map((p) => <ProjectRow key={p.id} p={p} />)}</div>
          </Section>
          <Section><AddButton block /></Section>
        </>
      )}
      {list.hidden.length > 0 && (
        <Section>
          <div class="list">
            <NavRow icon={EyeOff} title="Hidden projects" value={String(list.hidden.length)} onClick={() => push({ s: 'hidden' })} />
          </div>
        </Section>
      )}
    </Page>
  );
}

// ---- one Project --------------------------------------------------------------------------------
export function ProjectScreen({ id }: { id: string }) {
  const list = useProjects();
  const online = useHostReachable();
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const p = list?.projects.find((x) => x.id === id) ?? list?.hidden.find((x) => x.id === id);
  const hidden = !!list?.hidden.some((x) => x.id === id);

  if (!p) {
    return (
      <Page bar={<AppBar pushed title="Project" />}>
        {list ? <Empty icon={FolderGit2} title="This Project is gone" body="Its folder was moved or deleted." /> : <SkeletonRows rows={2} />}
      </Page>
    );
  }
  const onHide = async () => {
    setBusy(true); setErr('');
    try { await change('/api/projects/hide', p.id); back(); } catch (e) { setErr(reasonOf(e)); } finally { setBusy(false); }
  };
  return (
    <Page bar={<AppBar pushed title={p.name} sub={p.path} />} action={<RemoteControlAction p={p} />}>
      <RemoteControlCard p={p} />
      <Section>
        <div class="card">
          <div class="kv"><span>Folder</span><span class="mono">{p.path}</span></div>
          <div class="kv"><span>Listed because</span><span>{p.added ? 'You added it' : 'It is a repo in ~/dev/projects'}</span></div>
        </div>
      </Section>
      {!hidden && (
        <Section>
          <div class="stack">
            <button type="button" class="btn btn-block" onClick={onHide} disabled={!online || busy} aria-busy={busy}>
              {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Hiding</span></> : <><Icon of={EyeOff} />Hide from Projects</>}
            </button>
            {err && <FieldError reason={err} />}
          </div>
        </Section>
      )}
    </Page>
  );
}

const RC_SAYS: Record<RCState, string> = {
  running: 'Steer it from the Claude app or claude.ai/code.',
  starting: 'Starting in a tmux window on the Host.',
  stopped: 'Turn it on to reach this Project from the Claude app.',
  failed: 'Fix what it says, then turn it on again.',
};

const SPAWNS: { v: Spawn; label: string }[] = [{ v: 'same-dir', label: 'This folder' }, { v: 'worktree', label: 'A new worktree' }];

function RemoteControlCard({ p }: { p: Project }) {
  const rc = useRemoteControl(p);
  const online = useHostReachable();
  const [spawnBusy, setSpawnBusy] = useState<Spawn | null>(null);
  const [spawnErr, setSpawnErr] = useState('');
  const onSpawn = async (mode: Spawn) => {
    if (mode === p.spawn) return;
    setSpawnBusy(mode); setSpawnErr('');
    try {
      projectList.set(await post<ProjectList>('/api/projects/spawn', { path: p.id, mode }));
    } catch (e) {
      setSpawnErr(reasonOf(e));
    } finally {
      setSpawnBusy(null);
    }
  };
  const spawnNote = !p.git ? 'A new worktree needs a git repo; this folder is not one.'
    : rc.on ? 'A change applies the next time Remote Control starts.'
    : p.spawn === 'worktree' ? 'Each new session gets its own git worktree, so parallel sessions do not collide.'
    : 'Every session works in this folder.';
  return (
    <Section>
      <div class="card">
        <div class="kv-control">
          <div>
            <h2 class="kv-control-title">Remote Control</h2>
            <RCStatus rc={p.rc} />
          </div>
          <Switch on={rc.on} busy={rc.busy} disabled={rc.disabled} label={`Remote Control for ${p.name}`} onChange={rc.set} />
        </div>
        {p.rc.state === 'failed' && p.rc.reason && <FieldError reason={p.rc.reason} />}
        {rc.err && <FieldError reason={rc.err} />}
        <p class="meta">{RC_SAYS[p.rc.state]}</p>
        <div class="divide field-wrap">
          <span class="field-label" id="spawn-label">New Claude sessions start in</span>
          <div class="seg" role="group" aria-labelledby="spawn-label">
            {SPAWNS.map((c) => (
              <button type="button" key={c.v} aria-pressed={p.spawn === c.v} onClick={() => onSpawn(c.v)}
                disabled={!online || !!spawnBusy || (c.v === 'worktree' && !p.git)} aria-busy={spawnBusy === c.v || undefined}>
                {spawnBusy === c.v && <span class="spin spin-sm" aria-hidden="true" />}{c.label}
              </button>
            ))}
          </div>
          <p class="meta">{spawnNote}</p>
          {spawnErr && <FieldError reason={spawnErr} />}
        </div>
      </div>
    </Section>
  );
}

/** The bottom bar: open the Project's sessions while Remote Control runs, otherwise start it. */
function RemoteControlAction({ p }: { p: Project }) {
  const rc = useRemoteControl(p);
  if (p.rc.state === 'running') {
    return (
      <a class="btn btn-primary" href={p.rc.url || 'https://claude.ai/code'} target="_blank" rel="noopener noreferrer">
        <Icon of={ExternalLink} />Open in Claude app
      </a>
    );
  }
  const starting = rc.busy;
  return (
    <button type="button" class="btn btn-primary" onClick={() => rc.set(true)} disabled={rc.disabled || starting} aria-busy={starting}>
      {starting ? <><span class="spin" aria-hidden="true" /><span class="sr">Starting Remote Control</span></> : <><Icon of={Radio} />Start Remote Control</>}
    </button>
  );
}

// ---- hidden Projects ----------------------------------------------------------------------------
function HiddenRow({ p }: { p: Project }) {
  const online = useHostReachable();
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const onShow = async () => {
    setBusy(true); setErr('');
    try { await change('/api/projects/show', p.id); } catch (e) { setErr(reasonOf(e)); setBusy(false); }
  };
  return (
    <div class="row">
      <div class="row-main">
        <span class="row-lead"><Icon of={p.added ? Folder : FolderGit2} /></span>
        <div class="row-text">
          <span class="row-title ellip">{p.name}</span>
          <span class="row-meta mono ellip">{p.path}</span>
          {err && <FieldError reason={err} />}
        </div>
      </div>
        <span class="row-trail">
          <button type="button" class="btn" onClick={onShow} disabled={!online || busy} aria-busy={busy}
            aria-label={busy ? `Showing ${p.name}` : `Show ${p.name}`}>
            {busy ? <span class="spin" aria-hidden="true" /> : 'Show'}
          </button>
        </span>
    </div>
  );
}

export function HiddenProjects() {
  const list = useProjects();
  return (
    <Page bar={<AppBar pushed title="Hidden projects" />}>
      {!list ? <SkeletonRows rows={3} />
        : list.hidden.length === 0 ? <Empty icon={EyeOff} title="No hidden Projects" body="Projects you hide are listed here, so you can show them again." />
        : (
          <Section>
            <div class="list">{list.hidden.map((p) => <HiddenRow key={p.id} p={p} />)}</div>
          </Section>
        )}
    </Page>
  );
}

// ---- add a folder -------------------------------------------------------------------------------
export function AddProjectSheet({ open }: { open: boolean }) {
  const online = useHostReachable();
  const [path, setPath] = useState('~/');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  useEffect(() => { if (open) { setPath('~/'); setErr(''); setBusy(false); } }, [open]);

  const onSubmit = async (e: Event) => {
    e.preventDefault();
    if (busy || !online) return;
    setBusy(true); setErr('');
    try {
      await change('/api/projects', path);
      query.set('');
      closeSheet();
    } catch (x) {
      setErr(reasonOf(x));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet title="Add a folder as a Project" open={open}>
      <form class="sheet-form" onSubmit={onSubmit}>
        <TextField id="add-path" label="Folder" value={path} onInput={(v) => { setPath(v); setErr(''); }} mono
          hint="Any folder under ~, or ~ itself." error={err} enterkeyhint="go" />
        <button type="submit" class="btn btn-primary btn-block" disabled={!online || busy} aria-busy={busy}>
          {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Adding</span></> : 'Add'}
        </button>
      </form>
    </Sheet>
  );
}
