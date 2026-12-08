import { useEffect, useState } from 'preact/hooks';
import { WifiOff } from 'lucide-preact';
import { Icon } from './Icon';
import { ago } from './time';
import { lastSeen, link, retry } from '../api';
import { useStore } from '../store';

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
