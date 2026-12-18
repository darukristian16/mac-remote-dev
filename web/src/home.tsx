/**
 * Home, the inbox: what needs the owner, most urgent first, each with the one action that resolves it;
 * then the Pinned projects, other Projects with a Claude session running, recent Quick commands and
 * earlier items. A Claude session card is read from the Sessions board and goes when the session moves
 * on; the others are items the Host keeps, so dismissing one dismisses it on every device.
 */
import type { LucideIcon } from 'lucide-preact';
import { CheckCircle2, Container, HardDrive, SquareTerminal, Terminal, WifiOff, X } from 'lucide-preact';
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { get, inboxChanged, link, post } from './api';
import { openScreens, push } from './nav';
import { projectList, ProjectRow, useProjects } from './projects';
import { RunState, since, useRuns, type Run } from './quick';
import { act, ActionButton, busy, DOING, failures, useServices } from './services';
import { opens, projectOf, reasonOf, running, sessionList, sessionName, useMinuteTick, useSessions, type Session } from './sessions';
import { Store, useStore } from './store';
import { FieldError } from './ui/Field';
import { showToast } from './ui/Toast';
import { Icon } from './ui/Icon';
import { Section } from './ui/Page';
import { useHostReachable } from './ui/UnreachableBanner';

export interface InboxItem {
  id: string; kind: 'service' | 'run' | 'disk' | 'tailscale'; ref?: string; title: string; body?: string; at: string; read: boolean; settled?: string;
}

/** What the Host keeps for Home; kept while the Host is unreachable. */
export const inbox = new Store<InboxItem[] | null>(null);

/** The newest answer wins: a read that was asked before a change must not undo the change's answer. */
let latest = 0;
function keep(my: number, items: InboxItem[]) { if (my === latest) inbox.set(items); }

async function loadInbox() {
  const my = ++latest;
  try { keep(my, (await get<{ items: InboxItem[] }>('/api/inbox')).items); } catch { /* the banner says it */ }
}

/** The items, read when Home opens, when the Host comes back, and when the Host says they changed. */
export function useInbox(): InboxItem[] | null {
  const l = useStore(link);
  const changed = useStore(inboxChanged);
  useEffect(() => { if (l === 'online') void loadInbox(); }, [l, changed]);
  return useStore(inbox);
}

/** Sessions that need the owner or failed: the cards read from the Sessions board. */
const asks = (list: Session[] | null) => (list ?? []).filter((x) => running(x) && (x.status === 'needs_you' || x.status === 'failed'));

/** How many cards Home has: the number on the Home tab. */
export function useUnread(): number {
  const items = useInbox();
  const sessions = useStore(sessionList);
  return asks(sessions).length + (items?.filter((x) => !x.read).length ?? 0);
}

const RANK: Record<InboxItem['kind'], number> = { service: 0, disk: 1, tailscale: 2, run: 3 };
const ICON: Record<InboxItem['kind'], LucideIcon> = { service: Container, disk: HardDrive, tailscale: WifiOff, run: Terminal };

type Tone = 'bad' | 'warn' | 'ok' | 'info';

function Card({ tone, icon, title, body, when, onDismiss, children }: {
  tone: Tone; icon: LucideIcon; title: string; body?: string; when: string; onDismiss?: () => void; children: ComponentChildren;
}) {
  return (
    <article class={`alert ${tone}`}>
      <span class="badge-ic"><Icon of={icon} /></span>
      <div>
        <div class="a-title">{title}</div>
        <div class="meta">{[body, when].filter(Boolean).join(' · ')}</div>
      </div>
      {onDismiss ? <button type="button" class="iconbtn" onClick={onDismiss} aria-label={`Dismiss ${title}`}><Icon of={X} /></button> : <span />}
      <div class="btns">{children}</div>
    </article>
  );
}

const age = (iso: string) => since(iso);

async function change(path: string, body: unknown) {
  const my = ++latest;
  try {
    keep(my, (await post<{ items: InboxItem[] }>(path, body)).items);
  } catch (e) {
    // The card stays: say why, and read what the Host has.
    showToast({ message: reasonOf(e) });
    void loadInbox();
  }
}

const dismiss = (id: string) => change('/api/inbox/dismiss', { id });
const clearAll = () => change('/api/inbox/clear', {});

/** Where an item leads: the screen it is about, or the tab of it when that cannot open. */
function open(x: InboxItem) {
  if (x.kind === 'service' && x.ref) push({ s: 'service', id: x.ref });
  else if (x.kind === 'run' && x.ref) push({ s: 'run', id: x.ref });
  else push({ s: 'host' });
}

function SessionCard({ x }: { x: Session }) {
  const p = projectOf(x);
  const failed = x.status === 'failed';
  const name = p?.name ?? x.project.split('/').filter(Boolean).pop() ?? x.project;
  return (
    <Card tone={failed ? 'bad' : 'warn'} icon={SquareTerminal} title={`${name} · ${failed ? 'Failed' : 'Needs you'}`}
      body={x.detail || sessionName(x)} when={age(x.changed)}>
      <button type="button" class="btn btn-primary"
        onClick={() => (opens(x) ? push({ s: 'session', id: x.id }) : openScreens('sessions', []))}>Open</button>
    </Card>
  );
}

function ServiceCard({ x }: { x: InboxItem }) {
  const online = useHostReachable();
  const list = useServices();
  const all = useStore(busy);
  const failed = useStore(failures);
  const why = x.ref ? failed[x.ref] : undefined;
  const svc = list?.groups.flatMap((g) => g.services).find((s) => s.id === x.ref);
  const doing = x.ref ? all[x.ref] : undefined;
  return (
    <Card tone="bad" icon={Container} title={x.title} body={x.body} when={age(x.at)} onDismiss={() => void dismiss(x.id)}>
      {svc && (
        <ActionButton class="btn btn-primary" doing={!!doing} busyWord={`${DOING[doing ?? 'restart']} ${svc.name}`} disabled={!online}
          label={`Restart ${svc.name}`} onClick={() => act(svc, 'restart')}>Restart</ActionButton>
      )}
      <button type="button" class="btn" onClick={() => open(x)}>Logs</button>
      {why && <FieldError reason={why} />}
    </Card>
  );
}

function ItemCard({ x, runs }: { x: InboxItem; runs: Run[] | null }) {
  if (x.kind === 'service') return <ServiceCard x={x} />;
  const run = x.kind === 'run' ? runs?.find((r) => r.id === x.ref) : undefined;
  const tone: Tone = x.kind === 'run' ? (run && run.state !== 'done' ? 'warn' : 'ok') : 'warn';
  const label = x.kind === 'run' ? 'See output' : x.kind === 'disk' ? 'Open Host health' : 'Details';
  return (
    <Card tone={tone} icon={ICON[x.kind]} title={x.title} body={x.body} when={age(x.at)} onDismiss={() => void dismiss(x.id)}>
      <button type="button" class="btn" onClick={() => open(x)}>{label}</button>
    </Card>
  );
}

export function HomeBody() {
  const items = useInbox();
  const sessions = useSessions();
  const projects = useProjects();
  const runs = useRuns();
  useStore(projectList);
  useMinuteTick();
  const [cleared, setCleared] = useState(false);
  const online = useHostReachable();

  const asking = asks(sessions).sort((a, b) => (a.status === b.status ? Date.parse(b.changed) - Date.parse(a.changed) : a.status === 'needs_you' ? -1 : 1));
  const unread = (items ?? []).filter((x) => !x.read).sort((a, b) => RANK[a.kind] - RANK[b.kind] || Date.parse(b.at) - Date.parse(a.at));
  const earlier = (items ?? []).filter((x) => x.read).sort((a, b) => Date.parse(b.settled ?? b.at) - Date.parse(a.settled ?? a.at)).slice(0, 4);
  const cards = asking.length + unread.length;
  const live = (sessions ?? []).filter(running);
  const pinned = projects?.projects.filter((p) => p.pinned) ?? [];
  const also = projects?.projects.filter((p) => !p.pinned && live.some((x) => x.project === p.id)) ?? [];
  const row = (p: (typeof pinned)[number]) => <ProjectRow key={p.id} p={p} sessions={live.filter((x) => x.project === p.id)} />;

  return (
    <>
      <Section title={`Needs you${cards ? ` · ${cards}` : ''}`}
        action={unread.length > 0 && cards > 1 && (
          <button type="button" class="btn" disabled={!online || cleared} onClick={() => { setCleared(true); void clearAll().finally(() => setCleared(false)); }}>Clear all</button>
        )}>
        {cards === 0 ? (
          <div class="card empty">
            <span class="empty-ic"><Icon of={CheckCircle2} size="bar" /></span>
            <h2>All quiet</h2>
            <p>Nothing has crashed and nothing is waiting for you.</p>
          </div>
        ) : (
          <div class="stack">
            {asking.map((x) => <SessionCard key={x.id} x={x} />)}
            {unread.map((x) => <ItemCard key={x.id} x={x} runs={runs} />)}
          </div>
        )}
      </Section>
      <Section title="Pinned projects">
        {pinned.length ? <div class="list">{pinned.map(row)}</div>
          : <div class="card"><p class="meta">Pin a Project to keep it here, one tap from its Claude sessions.</p></div>}
      </Section>
      {also.length > 0 && <Section title="Also running"><div class="list">{also.map(row)}</div></Section>}
      {!!runs?.length && (
        <Section title="Recent Quick commands">
          <div class="list">
            {runs.slice(0, 3).map((r) => (
              <div class="row" key={r.id}>
                <button type="button" class="row-main" onClick={() => push({ s: 'run', id: r.id })}>
                  <span class="row-text">
                    <span class="row-title">{r.name}</span>
                    <span class="row-meta">{projectName(r.project)} · <RunState r={r} /> · {since(r.ended ?? r.started)}</span>
                  </span>
                </button>
              </div>
            ))}
          </div>
        </Section>
      )}
      {earlier.length > 0 && (
        <Section title="Earlier">
          <div class="list">
            {earlier.map((x) => (
              <div class="row" key={x.id}>
                <button type="button" class="row-main" onClick={() => open(x)}>
                  <span class="row-lead"><Icon of={ICON[x.kind]} /></span>
                  <span class="row-text">
                    <span class="row-title">{x.title}</span>
                    <span class="row-meta">{[x.body, age(x.at)].filter(Boolean).join(' · ')}</span>
                  </span>
                </button>
              </div>
            ))}
          </div>
        </Section>
      )}
    </>
  );

  function projectName(id: string): string {
    return projectList.value?.projects.find((p) => p.id === id)?.name ?? id.split('/').filter(Boolean).pop() ?? id;
  }
}
