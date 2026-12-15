/**
 * Notifications on this device: the service worker, the push subscription and its sheet, and the
 * screen a tapped notification opens.
 */
import { Bell, BellOff, Send } from 'lucide-preact';
import { useEffect, useState } from 'preact/hooks';
import { ApiError, get, post } from './api';
import { openScreens } from './nav';
import type { ServiceList } from './services';
import type { Session } from './sessions';
import { Store, useStore } from './store';
import { FieldError } from './ui/Field';
import { Icon } from './ui/Icon';
import { Sheet, useResetOnReopen } from './ui/Sheet';
import { useHostReachable } from './ui/UnreachableBanner';

export type Notify = 'unsupported' | 'blocked' | 'off' | 'on';

export const notify = new Store<Notify>('off');
export const NOTIFY_WORD: Record<Notify, string> = { unsupported: 'Not available', blocked: 'Blocked', off: 'Off', on: 'On' };

const supported = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;

async function manager(): Promise<PushManager> {
  return (await navigator.serviceWorker.ready).pushManager;
}

const bytes = (key: string) => Uint8Array.from(atob(key.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));

function sameKey(sub: PushSubscription, key: Uint8Array): boolean {
  const own = sub.options.applicationServerKey;
  if (!own) return true;
  const a = new Uint8Array(own);
  return a.length === key.length && a.every((v, i) => v === key[i]);
}

/** Subscribes this browser with the Console's key (replacing one made for another key) and tells the Console. */
async function subscribe(): Promise<void> {
  const { key } = await get<{ key: string }>('/api/push');
  const pm = await manager();
  let sub = await pm.getSubscription();
  if (sub && !sameKey(sub, bytes(key))) { await sub.unsubscribe(); sub = null; }
  sub ??= await pm.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(key) });
  const { endpoint, keys } = sub.toJSON();
  await post('/api/push/subscribe', { endpoint, p256dh: keys?.p256dh, auth: keys?.auth });
}

// One change at a time: a re-subscribe still under way would undo an Off.
let last: Promise<unknown> = Promise.resolve();
function inTurn<T>(act: () => Promise<T>): Promise<T> {
  const next = last.then(act, act);
  last = next.catch(() => {});
  return next;
}

/** What this device does now. A subscription it has is sent again, so a Console that lost it gets it back. */
const refresh = () => inTurn(async () => {
  if (!supported) return notify.set('unsupported');
  if (Notification.permission === 'denied') return notify.set('blocked');
  const sub = await (await manager()).getSubscription();
  if (!sub || Notification.permission !== 'granted') return notify.set('off');
  notify.set('on');
  try { await subscribe(); } catch { /* the Console is away: the next start sends it */ }
});

async function turnOn() {
  // Asked first, while the tap still counts.
  if ((await Notification.requestPermission()) !== 'granted') return refresh();
  return inTurn(async () => {
    try {
      await subscribe();
      notify.set('on');
    } catch (e) {
      await (await (await manager()).getSubscription())?.unsubscribe();
      notify.set('off');
      // The browser's own words for a refused subscription say little on their own.
      throw e instanceof ApiError ? e : new Error(`This browser could not subscribe: ${(e as Error).message}`);
    }
  });
}

const turnOff = () => inTurn(async () => {
  const sub = await (await manager()).getSubscription();
  notify.set('off');
  if (!sub) return;
  await sub.unsubscribe();
  // If the Console does not hear this, the push service tells it at the next send.
  try { await post('/api/push/unsubscribe', { endpoint: sub.endpoint }); } catch { /* see above */ }
});

async function sendTest() {
  const sub = await (await manager()).getSubscription();
  await post('/api/push/test', { endpoint: sub?.endpoint ?? '' });
}

/**
 * Opens what a notification is about: a session's Terminal screen, a container's screen, a Quick command's
 * run or Host health; or the tab, if that one cannot open.
 */
async function openFrom(url: string) {
  const open = new URL(url, location.origin).searchParams.get('open');
  if (open === 'host') { openScreens('home', [{ s: 'host' }]); return; }
  const [, what, id] = open?.match(/^(session|service|run):(.+)$/) ?? [];
  if (!id) return;
  if (what === 'run') {
    // The run's Project, then the run on top of it: Back goes to the Project.
    try { openScreens('projects', [{ s: 'project', id: (await get<{ project: string }>(`/api/runs/${encodeURIComponent(id)}`)).project }, { s: 'run', id }]); }
    catch { openScreens('projects', []); }
    return;
  }
  if (what === 'service') {
    let list: ServiceList = { groups: [] };
    try { list = await get<ServiceList>('/api/services'); } catch { /* the Services tab, with the banner */ }
    const there = list.groups.some((g) => g.services.some((s) => s.id === id));
    openScreens('services', there ? [{ s: 'service', id }] : []);
    return;
  }
  let list: Session[] = [];
  try { list = (await get<{ sessions: Session[] }>('/api/sessions')).sessions; } catch { /* the Sessions tab, with the banner */ }
  const x = list.find((s) => s.id === id);
  openScreens('sessions', x && x.status !== 'ended' && (x.owned || x.openable) ? [{ s: 'session', id }] : []);
}

/** Called once, after the page's navigation has started. */
export function startNotify() {
  const asked = location.search;
  if (asked) {
    history.replaceState(history.state, '', location.pathname);
    void openFrom(asked);
  }
  if (!supported) { notify.set('unsupported'); return; }
  navigator.serviceWorker.addEventListener('message', (e: MessageEvent<{ open?: string }>) => {
    if (e.data?.open) void openFrom(e.data.open);
  });
  navigator.serviceWorker.register('/sw.js').then(refresh).catch(() => notify.set('unsupported'));
}

// ---- sheet --------------------------------------------------------------------------------------
export function NotificationsSheet({ open }: { open: boolean }) {
  const state = useStore(notify);
  const online = useHostReachable();
  const [busy, setBusy] = useState<'off' | 'on' | 'test' | null>(null);
  const [err, setErr] = useState('');
  const [sent, setSent] = useState(false);
  const reset = () => { setErr(''); setSent(false); };
  useResetOnReopen(open, reset);
  // The permission may have changed in the Phone's settings since the page loaded.
  useEffect(() => { if (open && supported) void refresh(); }, [open]);

  const run = async (what: 'off' | 'on' | 'test', act: () => Promise<unknown>) => {
    reset();
    setBusy(what);
    try {
      await act();
      if (what === 'test') setSent(true);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(null);
    }
  };

  return (
    <Sheet title="Notifications" open={open}>
      {state === 'unsupported' ? <p class="meta">This browser cannot receive notifications. On the Phone, open the Console in Chrome or as the installed app.</p>
        : state === 'blocked' ? <p class="meta">Notifications are blocked for the Console. Allow them in Chrome's site settings or in the Phone's settings for the Console app, then open this again.</p>
        : <>
          <div class="seg" role="group" aria-label="Notifications">
            <button type="button" aria-pressed={state === 'off'} disabled={!online || !!busy} onClick={() => void run('off', turnOff)} aria-busy={busy === 'off'}>
              {busy === 'off' ? <span class="spin" aria-hidden="true" /> : <Icon of={BellOff} />}Off
            </button>
            <button type="button" aria-pressed={state === 'on'} disabled={!online || !!busy} onClick={() => void run('on', turnOn)} aria-busy={busy === 'on'}>
              {busy === 'on' ? <span class="spin" aria-hidden="true" /> : <Icon of={Bell} />}On
            </button>
          </div>
          <p class="meta">When a Claude session needs you, is done or has failed, or a container crashes or turns unhealthy. The choice is kept on this device only.</p>
          {state === 'on' && (
            <button type="button" class="btn btn-block" onClick={() => void run('test', sendTest)} disabled={!online || !!busy} aria-busy={busy === 'test'}>
              {busy === 'test' ? <><span class="spin" aria-hidden="true" /><span class="sr">Sending</span></> : <><Icon of={Send} />Send a test notification</>}
            </button>
          )}
          {sent && <p class="meta" role="status">Sent. It should arrive in a few seconds.</p>}
        </>}
      {err && <FieldError reason={err} />}
    </Sheet>
  );
}
