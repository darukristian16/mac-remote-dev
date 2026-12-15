/**
 * Projects: every repo in ~/dev/projects, plus folders the owner added, minus hidden ones. The list,
 * a Project's screen with its Claude sessions, the hidden Projects and the sheet that adds a folder.
 */
import { useEffect, useState } from 'preact/hooks';
import { EyeOff, Folder, FolderGit2, Pin, PinOff, Plus, Search } from 'lucide-preact';
import { AppBar } from './ui/AppBar';
import { Icon } from './ui/Icon';
import { Empty, NavRow, Page, Section } from './ui/Page';
import { FieldError, SearchField, TextField } from './ui/Field';
import { Sheet, useResetOnReopen } from './ui/Sheet';
import { SkeletonRows } from './ui/SkeletonRows';
import { StatusLabel } from './ui/StatusShape';
import { useHostReachable } from './ui/UnreachableBanner';
import { ApiError, get, link, post, projectsChanged } from './api';
import { back, closeSheet, openSheet, push } from './nav';
import { Store, useStore } from './store';
import { QuickCommands, RecentRuns } from './quick';
import { NewSessionAction, PastSessions, ProjectSessions, running, useSessions, type Session } from './sessions';

export interface Project { id: string; name: string; path: string; added: boolean; pinned: boolean; git: boolean }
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
async function change(path: '/api/projects' | '/api/projects/hide' | '/api/projects/show' | '/api/projects/pin' | '/api/projects/unpin', target: string) {
  projectList.set(await post<ProjectList>(path, { path: target }));
}

/** The search rule; internal/projects applies the same one to ?q=. */
function matches(p: Project, q: string): boolean {
  const n = q.trim().toLowerCase();
  return n === '' || p.name.toLowerCase().includes(n);
}

/** Reads the list when a screen opens, when the Host comes back, and when the Host says it changed. */
export function useProjects(): ProjectList | null {
  const list = useStore(projectList);
  const l = useStore(link);
  const changed = useStore(projectsChanged);
  useEffect(() => { if (l === 'online') void loadProjects(); }, [l, changed]);
  return list;
}

function reasonOf(e: unknown): string {
  return e instanceof ApiError || e instanceof Error ? e.message : String(e);
}

/** Pins or unpins a Project; the reply is the new list, so the Project moves between the sections. Keeps the reason when it cannot. */
function usePin(p: Project) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const toggle = async () => {
    setBusy(true); setErr('');
    try { await change(p.pinned ? '/api/projects/unpin' : '/api/projects/pin', p.id); } catch (e) { setErr(reasonOf(e)); }
    setBusy(false);
  };
  return { busy, err, toggle };
}

/** A Project: its running Claude sessions as a status (Needs you when one waits), or its folder when none runs; and Pin or Unpin. */
export function ProjectRow({ p, sessions }: { p: Project; sessions: Session[] }) {
  const online = useHostReachable();
  const pin = usePin(p);
  const n = sessions.length;
  const needs = sessions.some((x) => x.status === 'needs_you');
  return (
    <>
    <div class="row">
      <button type="button" class="row-main" onClick={() => push({ s: 'project', id: p.id })}>
        <span class="row-lead"><Icon of={p.added ? Folder : FolderGit2} /></span>
        <span class="row-text">
          <span class="row-title ellip">{p.name}</span>
          {n > 0
            ? <span class="row-meta">{needs
              ? <StatusLabel status="attention" word={`Needs you · ${n === 1 ? '1 session' : `${n} sessions`}`} />
              : <StatusLabel status="running" word={n === 1 ? '1 session' : `${n} sessions`} />}</span>
            : <span class="row-meta mono ellip">{p.path}</span>}
        </span>
      </button>
      <span class="row-trail">
        <button type="button" class="iconbtn" onClick={() => void pin.toggle()} disabled={!online || pin.busy} aria-busy={pin.busy}
          aria-label={`${pin.busy ? (p.pinned ? 'Unpinning' : 'Pinning') : (p.pinned ? 'Unpin' : 'Pin')} ${p.name}`}>
          {pin.busy ? <span class="spin" aria-hidden="true" /> : <Icon of={p.pinned ? PinOff : Pin} />}
        </button>
      </span>
    </div>
    {/* The reason in a row of its own: not inside the row's button, where tapping it would open the Project. */}
    {pin.err && (
      <div class="row">
        <div class="row-main"><div class="row-text"><FieldError reason={pin.err} /></div></div>
      </div>
    )}
    </>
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
  const sessions = useSessions();
  const bar = <AppBar title="Projects" />;

  if (!list) {
    return <Page bar={bar}>{err ? <Section><p class="card">{err}</p></Section> : <SkeletonRows />}</Page>;
  }
  const shown = list.projects.filter((p) => matches(p, q));
  // The Host lists pinned Projects first; the page keeps them in a section of their own.
  const pinned = shown.filter((p) => p.pinned);
  const rest = shown.filter((p) => !p.pinned);
  const row = (p: Project) => <ProjectRow key={p.id} p={p} sessions={sessions?.filter((x) => x.project === p.id && running(x)) ?? []} />;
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
          {pinned.length > 0 && (
            <Section title="Pinned projects">
              <div class="list">{pinned.map(row)}</div>
            </Section>
          )}
          {rest.length > 0 && (
            <Section title={pinned.length > 0 ? 'Other projects' : 'All projects'}>
              <div class="list">{rest.map(row)}</div>
            </Section>
          )}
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
  const pin = usePin(p ?? { id, name: '', path: '', added: false, pinned: false, git: false });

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
    <Page bar={<AppBar pushed title={p.name} sub={p.path} />} action={<NewSessionAction p={p} />}>
      <ProjectSessions p={p} />
      <QuickCommands p={p} />
      <RecentRuns p={p} />
      <PastSessions p={p} />
      <Section>
        <div class="card">
          <div class="kv"><span>Folder</span><span class="mono">{p.path}</span></div>
          <div class="kv"><span>Listed because</span><span>{p.added ? 'You added it' : 'It is a repo in ~/dev/projects'}</span></div>
        </div>
      </Section>
      {!hidden && (
        <Section>
          <div class="stack">
            <button type="button" class="btn btn-block" onClick={() => void pin.toggle()} disabled={!online || busy || pin.busy} aria-busy={pin.busy}>
              {pin.busy
                ? <><span class="spin" aria-hidden="true" /><span class="sr">{p.pinned ? 'Unpinning' : 'Pinning'}</span></>
                : <><Icon of={p.pinned ? PinOff : Pin} />{p.pinned ? 'Unpin' : 'Pin'}</>}
            </button>
            {pin.err && <FieldError reason={pin.err} />}
            <button type="button" class="btn btn-block" onClick={onHide} disabled={!online || busy || pin.busy} aria-busy={busy}>
              {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Hiding</span></> : <><Icon of={EyeOff} />Hide from Projects</>}
            </button>
            {err && <FieldError reason={err} />}
          </div>
        </Section>
      )}
    </Page>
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
  useResetOnReopen(open, () => { setPath('~/'); setErr(''); setBusy(false); });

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
