import { useEffect, useState } from 'preact/hooks';
import { WifiOff } from 'lucide-preact';
import { Icon } from './Icon';
import { lastSeen, link, retry } from '../api';
import { useStore } from '../store';

function ago(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s} s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min ago`;
  return `${Math.round(m / 60)} h ago`;
}

/** Shown on every screen while the Host is not answering. The page keeps its last data. */
export function UnreachableBanner() {
  const l = useStore(link);
  const seen = useStore(lastSeen);
  const [, tick] = useState(0);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (l !== 'unreachable') return;
    const t = setInterval(() => tick((n) => n + 1), 5000);
    return () => clearInterval(t);
  }, [l]);
  if (l !== 'unreachable') return null;
  const onRetry = async () => { setBusy(true); try { await retry(); } finally { setBusy(false); } };
  return (
    <div class="banner" role="alert">
      <Icon of={WifiOff} size="bar" class="banner-ic" />
      <div class="banner-text">
        <b>Host unreachable</b>
        <span class="meta">{seen ? `Showing what we saw ${ago(Date.now() - seen)}. Retrying…` : 'Retrying…'}</span>
      </div>
      <button type="button" class="btn" onClick={onRetry} aria-busy={busy}>
        {busy ? <><span class="spin" aria-hidden="true" /><span class="sr">Retrying</span></> : 'Retry'}
      </button>
    </div>
  );
}

/** True while the Host answers. Controls that change the Host are disabled when it is false. */
export function useHostReachable(): boolean {
  return useStore(link) === 'online';
}
