/**
 * The Console API and whether the Host is answering.
 *
 * Reachability comes from the live stream: the server says hello with its heartbeat interval and then
 * pings. A stream that errors, or stays silent for 2.5 heartbeats, means the Host is unreachable.
 * Failed fetches count too. While unreachable the page keeps showing the last data it had.
 */
import { Store } from './store';

export type Link = 'connecting' | 'online' | 'unreachable';

export interface HostInfo { name: string; version: string; device: string }

export const link = new Store<Link>('connecting');
/** When the Host last answered (ms since epoch), or 0. */
export const lastSeen = new Store<number>(0);
export const hostInfo = new Store<HostInfo | null>(null);
/** Counts the stream's "projects" events: a Project's state changed on the Host, read the list again. */
export const projectsChanged = new Store<number>(0);
/** Counts the stream's "sessions" events: a Claude session started or ended on the Host. */
export const sessionsChanged = new Store<number>(0);
/** Counts the stream's "services" events: a container changed on the Host. */
export const servicesChanged = new Store<number>(0);

/** Counts the stream's "health" events: the Host's disk, CPU, memory or Tailscale changed, read it again. */
export const healthChanged = new Store<number>(0);

/** Counts the stream's "runs" events: a Quick command run started or ended on the Host. */
export const runsChanged = new Store<number>(0);

/** Counts the stream's "inbox" events: an item on Home was added, ended or dismissed. */
export const inboxChanged = new Store<number>(0);

export class ApiError extends Error {
  constructor(public status: number, message: string) { super(message); }
}

function seen() { lastSeen.set(Date.now()); link.set('online'); }
function lost() { link.set('unreachable'); }

export async function get<T>(path: string): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, { headers: { Accept: 'application/json' }, cache: 'no-store' });
  } catch (e) {
    lost();
    throw new ApiError(0, "Can't reach the Host.");
  }
  if (res.status >= 502 && res.status <= 504) { lost(); throw new ApiError(res.status, "Can't reach the Host."); }
  seen();
  if (!res.ok) {
    let reason = res.statusText;
    try { reason = ((await res.json()) as { error?: string }).error ?? reason; } catch { /* not JSON */ }
    throw new ApiError(res.status, reason);
  }
  return (await res.json()) as T;
}

/** Sends a change as JSON. Every change returns the new state, or an error with a reason. */
export async function post<T>(path: string, body: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, {
      method: 'POST', cache: 'no-store',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  } catch {
    lost();
    throw new ApiError(0, "Can't reach the Host.");
  }
  if (res.status >= 502 && res.status <= 504) { lost(); throw new ApiError(res.status, "Can't reach the Host."); }
  seen();
  if (!res.ok) {
    let reason = res.statusText;
    try { reason = ((await res.json()) as { error?: string }).error ?? reason; } catch { /* not JSON */ }
    throw new ApiError(res.status, reason);
  }
  return (await res.json()) as T;
}

/** Text of a static file served with the page, such as a licence. */
export async function getText(path: string): Promise<string> {
  let res: Response;
  try { res = await fetch(path); } catch { lost(); throw new ApiError(0, "Can't reach the Host."); }
  if (!res.ok) throw new ApiError(res.status, res.statusText);
  seen();
  return res.text();
}

// ---- live stream --------------------------------------------------------------------------------
let es: EventSource | null = null;
let watchdog = 0;
let reconnect = 0;
let heartbeat = 15000;

function arm() {
  clearTimeout(watchdog);
  watchdog = window.setTimeout(() => { lost(); connect(); }, heartbeat * 2.5);
}

/** Opens (or reopens) the live stream. */
export function connect() {
  clearTimeout(reconnect);
  es?.close();
  es = new EventSource('/api/events');
  arm();
  es.addEventListener('hello', (e) => {
    const d = JSON.parse((e as MessageEvent).data) as { heartbeat_ms?: number };
    if (d.heartbeat_ms) heartbeat = d.heartbeat_ms;
    seen(); arm();
    if (!hostInfo.value) void loadHost();
  });
  es.addEventListener('ping', () => { seen(); arm(); });
  es.addEventListener('projects', () => { seen(); arm(); projectsChanged.update((n) => n + 1); });
  es.addEventListener('sessions', () => { seen(); arm(); sessionsChanged.update((n) => n + 1); });
  es.addEventListener('services', () => { seen(); arm(); servicesChanged.update((n) => n + 1); });
  es.addEventListener('inbox', () => { seen(); arm(); inboxChanged.update((n) => n + 1); });
  es.addEventListener('runs', () => { seen(); arm(); runsChanged.update((n) => n + 1); });
  es.addEventListener('health', () => { seen(); arm(); healthChanged.update((n) => n + 1); });
  es.onerror = () => {
    lost();
    // The browser retries on its own while CONNECTING; a CLOSED stream (e.g. a 403 or 5xx) needs us.
    if (es?.readyState === EventSource.CLOSED) reconnect = window.setTimeout(connect, 3000);
  };
}

export async function loadHost() {
  try { hostInfo.set(await get<HostInfo>('/api/host')); } catch { /* the banner says it */ }
}

/** Retry now: from the banner's button. */
export async function retry() {
  connect();
  await loadHost();
}
