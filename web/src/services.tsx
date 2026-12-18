/**
 * Services: the Host's Docker containers by Compose project, each with its status and the owner's
 * Start, Stop and Restart.
 */
import { useEffect } from 'preact/hooks';
import { Boxes, Container, Play, RotateCw, Square } from 'lucide-preact';
import { get, link, post, servicesChanged } from './api';
import { Logs } from './logs';
import { push } from './nav';
import { useMinuteTick } from './sessions';
import { Store, useStore } from './store';
import { AppBar } from './ui/AppBar';
import { FieldError } from './ui/Field';
import { Icon } from './ui/Icon';
import { Empty, Page, Section } from './ui/Page';
import { SkeletonRows } from './ui/SkeletonRows';
import { StatusLabel, StatusShape, type Status as Shape } from './ui/StatusShape';
import { ago } from './ui/time';
import { hideToast, showToast } from './ui/Toast';
import { useHostReachable } from './ui/UnreachableBanner';

export interface Service {
  id: string; name: string; group: string; up?: boolean;
  status: 'running' | 'unhealthy' | 'crashed' | 'exited' | 'stopped';
  exit_code?: number; since?: string; port?: number; paused?: boolean;
}
export interface ServiceList { groups: { name: string; services: Service[] }[]; error?: string }

export const serviceList = new Store<ServiceList | null>(null);
const loadError = new Store('');
/** Why the last action on a container or a group failed, by its id or "group:<name>". */
export const failures = new Store<Record<string, string>>({});
/** What is being done now, by the same keys. */
export const busy = new Store<Record<string, Action>>({});

export type Action = 'start' | 'stop' | 'restart';
const DONE: Record<Action, string> = { start: 'started', stop: 'stopped', restart: 'restarted' };
export const DOING: Record<Action, string> = { start: 'Starting', stop: 'Stopping', restart: 'Restarting' };

/** The status of each container, and of each group as all of its containers'. */
const statusOf = (l: ServiceList | null) => new Map(l?.groups.flatMap((g) => [
  [`group:${g.name}`, g.services.map((x) => x.status).join()] as const,
  ...g.services.map((x) => [x.id, x.status] as const),
]));

export async function loadServices() {
  try {
    const next = await get<ServiceList>('/api/services');
    // A failure shown under a container is about the state it was in: a new state clears it.
    const was = statusOf(serviceList.value), is = statusOf(next);
    failures.update((f) => Object.fromEntries(Object.entries(f).filter(([key]) => was.get(key) === is.get(key))));
    serviceList.set(next);
    loadError.set('');
  } catch (e) {
    loadError.set((e as Error).message);
  }
}

/** The list, read again when the Host says a container changed. */
export function useServices(): ServiceList | null {
  const l = useStore(link);
  const changed = useStore(servicesChanged);
  useEffect(() => { if (l === 'online') void loadServices(); }, [l, changed]);
  return useStore(serviceList);
}

/** Does one action, once at a time per key; says what was done, or keeps why not. */
async function run(key: string, action: Action, path: string, body: unknown, done: string, undo?: () => void) {
  if (busy.value[key]) return;
  hideToast();
  busy.update((b) => ({ ...b, [key]: action }));
  failures.update(({ [key]: _, ...rest }) => rest);
  try {
    serviceList.set(await post<ServiceList>(path, body));
    showToast({ message: done, action: undo && { label: 'Undo', run: undo } });
  } catch (e) {
    // Read what the failure left behind first: the reason belongs to that state, and stays with it.
    await loadServices();
    failures.update((f) => ({ ...f, [key]: (e as Error).message }));
  } finally {
    busy.update(({ [key]: _, ...rest }) => rest);
  }
}

export function act(x: Pick<Service, 'id' | 'name'>, action: Action) {
  void run(x.id, action, `/api/services/${x.id}/${action}`, {}, `${x.name} ${DONE[action]}`,
    action === 'stop' ? () => act(x, 'start') : undefined);
}

const SHAPE: Record<Service['status'], Shape> = { running: 'running', unhealthy: 'attention', crashed: 'failed', exited: 'failed', stopped: 'stopped' };

function word(x: Service): string {
  if (x.status === 'exited') return `Exited (${x.exit_code})`;
  return x.status[0].toUpperCase() + x.status.slice(1);
}

/** How long, in the Console's short form. Containers run and lie stopped for weeks: past two days, hours say little. */
function since(iso: string): string {
  const ms = Date.now() - Date.parse(iso);
  const days = Math.floor(ms / 86_400_000);
  return days >= 2 ? `${days} d ago` : ago(ms);
}

/** What goes with the word: how long it has been up, or how and when it ended. */
function detail(x: Service): string {
  const t = x.since ? since(x.since) : '';
  if (x.paused) return 'Paused';
  if (x.status === 'running' || x.status === 'unhealthy') return t && `up ${t.replace(' ago', '')}`;
  if (x.status === 'crashed') return [x.exit_code ? `exit ${x.exit_code}` : '', x.up ? 'restarting' : t].filter(Boolean).join(' · ');
  return t;
}

/** A button that shows a spinner while its action is under way. */
export function ActionButton({ doing, busyWord, class: cls, disabled, onClick, label, children }: {
  doing: boolean; busyWord: string; class: string; disabled: boolean; onClick: () => void; label?: string; children: preact.ComponentChildren;
}) {
  return (
    <button type="button" class={cls} onClick={onClick} disabled={disabled || doing} aria-busy={doing} aria-label={doing ? undefined : label}>
      {doing ? <><span class="spin" aria-hidden="true" /><span class="sr">{busyWord}</span></> : children}
    </button>
  );
}

function ServiceRow({ x }: { x: Service }) {
  const online = useHostReachable();
  const all = useStore(busy);
  const doing = all[x.id] ?? (x.up ? all[`group:${x.group}`] : undefined);
  const why = useStore(failures)[x.id];
  const d = detail(x);
  return (
    <div class="row">
      <button type="button" class="row-main" onClick={() => push({ s: 'service', id: x.id })}>
        <span class="row-lead"><StatusShape status={SHAPE[x.status]} /></span>
        <span class="row-text">
          <span class="row-title">{x.name}</span>
          <span class="row-meta"><span class="row-status">{word(x)}</span>{d && ` · ${d}`}{x.port ? ` · :${x.port}` : ''}</span>
        </span>
      </button>
      {x.status === 'crashed' && (
        <span class="row-trail">
          <ActionButton class="btn btn-primary" doing={!!doing} busyWord={`${DOING[doing ?? 'restart']} ${x.name}`} disabled={!online}
            label={`Restart ${x.name}`} onClick={() => act(x, 'restart')}>Restart</ActionButton>
        </span>
      )}
      {why && (
        <div class="ask-err">
          <FieldError reason={why} />
          <button type="button" class="btn" onClick={() => push({ s: 'service', id: x.id })} aria-label={`Logs of ${x.name}`}>Logs</button>
        </div>
      )}
    </div>
  );
}

function Group({ name, services }: { name: string; services: Service[] }) {
  const online = useHostReachable();
  const key = `group:${name}`;
  const all = useStore(busy);
  const doing = all[key];
  // A restart of all would undo a Stop still under way.
  const member = services.some((x) => all[x.id]);
  const why = useStore(failures)[key];
  // The same ones the Host restarts: what is down stays down, and Other is not a stack.
  const n = name === 'Other' ? 0 : services.filter((x) => x.up).length;
  const title = name === 'Other' ? name : `${name} · Compose`;
  return (
    <Section title={title} action={n > 1 && (
      <ActionButton class="btn" doing={!!doing} busyWord={`Restarting ${name}`} disabled={!online || member} label={`Restart all in ${name}`}
        onClick={() => void run(key, 'restart', '/api/services/group', { group: name }, `Restarted ${n} containers in ${name}`)}>
        Restart all
      </ActionButton>
    )}>
      {why && <FieldError reason={why} />}
      <div class="list">{services.map((x) => <ServiceRow key={x.id} x={x} />)}</div>
    </Section>
  );
}

export function Services() {
  const list = useServices();
  useMinuteTick();
  const err = useStore(loadError);
  const crashed = list?.groups.flatMap((g) => g.services).filter((x) => x.status === 'crashed').length ?? 0;
  const bar = <AppBar title="Services" actions={crashed > 0 && <span class="pill"><StatusShape status="failed" />{crashed} crashed</span>} />;
  return (
    <Page bar={bar}>
      {!list ? (err ? <Section><p class="card">{err}</p></Section> : <SkeletonRows />)
        : list.error ? <Empty icon={Boxes} title="Docker is not answering" body={list.error.replace(/^Docker is not answering on the Host: /, '')} />
        : list.groups.length === 0 ? <Empty icon={Boxes} title="No containers" body="Containers on the Host appear here, grouped by Compose project." />
        : list.groups.map((g) => <Group key={g.name} name={g.name} services={g.services} />)}
    </Page>
  );
}

export function ServiceScreen({ id }: { id: string }) {
  const list = useServices();
  const err = useStore(loadError);
  const online = useHostReachable();
  useMinuteTick();
  const all = useStore(busy);
  const why = useStore(failures)[id];
  const x = list?.groups.flatMap((g) => g.services).find((s) => s.id === id);
  const doing = all[id] ?? (x?.up ? all[`group:${x.group}`] : undefined);
  if (!x) {
    return (
      <Page bar={<AppBar pushed title="Container" />}>
        {!list ? (err ? <Section><p class="card">{err}</p></Section> : <SkeletonRows rows={2} />)
          : list.error ? <Empty icon={Container} title="Docker is not answering" body={list.error.replace(/^Docker is not answering on the Host: /, '')} />
          : <Empty icon={Container} title="This container is gone" body="It was removed or made again. Go Back to see what is there now." />}
      </Page>
    );
  }
  const up = x.status === 'running' || x.status === 'unhealthy' || !!x.up;
  const d = detail(x);
  return (
    <Page bar={<AppBar pushed title={x.name} sub={x.group === 'Other' ? 'Not in a Compose project' : `${x.group} · Compose`} />}
      action={(
        <ActionButton class={`btn${x.status === 'crashed' ? ' btn-primary' : ''}`} doing={doing === 'restart'} busyWord={`Restarting ${x.name}`}
          disabled={!online || !!doing} onClick={() => act(x, 'restart')}><Icon of={RotateCw} />Restart</ActionButton>
      )}>
      <Section>
        <div class="card">
          <div class="kv"><StatusLabel status={SHAPE[x.status]} word={word(x)} /><span class="meta">{d}</span></div>
          {x.port ? <div class="kv"><span>Port</span><span class="mono">:{x.port}</span></div> : null}
          {why && <FieldError reason={why} />}
          {up ? (
            <ActionButton class="btn btn-block" doing={doing === 'stop'} busyWord={`Stopping ${x.name}`} disabled={!online || !!doing}
              onClick={() => act(x, 'stop')}><Icon of={Square} />Stop</ActionButton>
          ) : (
            <ActionButton class="btn btn-block" doing={doing === 'start'} busyWord={`Starting ${x.name}`} disabled={!online || !!doing}
              onClick={() => act(x, 'start')}><Icon of={Play} />Start</ActionButton>
          )}
        </div>
      </Section>
      <Logs id={x.id} up={up} />
    </Page>
  );
}
