/**
 * Host health: what the Host's pill in Home's header says, and the numbers behind it. The Console
 * reads the Host every few seconds and tells the page when something changed at the precision shown.
 */
import { useEffect } from 'preact/hooks';
import { get, healthChanged, link } from './api';
import { Store, useStore } from './store';
import { Section } from './ui/Page';
import { StatusLabel, type Status } from './ui/StatusShape';

export interface HostHealth {
  ready: boolean;
  disk: { used_pct: number; free_bytes: number; total_bytes: number } | null;
  cpu_pct: number | null;
  memory: { used_bytes: number; total_bytes: number } | null;
  boot?: string;
  tailscale: { state: string; signed_in: 'yes' | 'no' | 'unknown' };
  warnings: { kind: string; word: string }[];
}

/** The Host as last read; kept while the Host is unreachable, so the last numbers stay on screen. */
export const health = new Store<HostHealth | null>(null);

async function load() {
  try { health.set(await get<HostHealth>('/api/health')); } catch { /* the banner says the Host is unreachable */ }
}

/** The Host's health, read now and again whenever the Host says it changed. */
export function useHealth(): HostHealth | null {
  const changed = useStore(healthChanged);
  const online = useStore(link) === 'online';
  // Again when the Host is back: a failed read or a missed event leaves nothing else to ask again.
  useEffect(() => { if (online) void load(); }, [changed, online]);
  return useStore(health);
}

const GB = 2 ** 30;

function size(bytes: number): string {
  const g = bytes / GB;
  if (g >= 100) return `${Math.round(g)} GB`;
  if (g >= 1) return `${g.toFixed(1).replace(/\.0$/, '')} GB`;
  return `${Math.round(bytes / 2 ** 20)} MB`;
}

/** How long the Host has been up: the two largest units. */
export function uptime(boot: string | undefined, now = Date.now()): string {
  if (!boot) return 'Unknown';
  const min = Math.max(0, Math.floor((now - Date.parse(boot)) / 60_000));
  const d = Math.floor(min / 1440), h = Math.floor((min % 1440) / 60), m = min % 60;
  if (d) return `${d} ${d === 1 ? 'day' : 'days'}${h ? ` ${h} h` : ''}`;
  if (h) return `${h} h${m ? ` ${m} min` : ''}`;
  return `${m} min`;
}

const TAILSCALE: Record<string, { status: Status; word: string }> = {
  Running: { status: 'running', word: 'Connected' },
  Starting: { status: 'attention', word: 'Starting' },
  Stopped: { status: 'attention', word: 'Off' },
  NeedsLogin: { status: 'failed', word: 'Signed out' },
  NeedsMachineAuth: { status: 'attention', word: 'Waiting for approval' },
};

function Meter({ label, value, pct, warn }: { label: string; value: string; pct: number | null; warn?: boolean }) {
  return (
    <div class="meter">
      <div class="kv"><span>{label}</span><span>{value}</span></div>
      {pct !== null && (
        <div class={`meter-bar${warn ? ' meter-warn' : ''}`} role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
          <span style={{ width: `${pct}%` }} />
        </div>
      )}
    </div>
  );
}

/** The six values: disk, CPU, memory, uptime, Tailscale and whether the Host is signed in to it. */
export function HealthSections() {
  const h = useHealth();
  if (!h?.ready) return <Section><div class="card"><div class="kv"><span>Reading the Host…</span></div></div></Section>;
  const d = h.disk, m = h.memory;
  const ts = TAILSCALE[h.tailscale.state] ?? { status: 'stopped' as Status, word: 'Unknown' };
  const full = h.warnings.some((w) => w.kind === 'disk');
  return (
    <>
      <Section>
        <div class="card">
          <Meter label="Disk" value={d ? `${d.used_pct}% · ${size(d.free_bytes)} free` : 'Unknown'} pct={d ? d.used_pct : null} warn={full} />
          {full && <StatusLabel status="attention" word="Nearly full" />}
          <Meter label="CPU" value={h.cpu_pct === null ? 'Unknown' : `${h.cpu_pct}%`} pct={h.cpu_pct} />
          <Meter label="Memory" value={m ? `${size(m.used_bytes)} of ${size(m.total_bytes)}` : 'Unknown'}
            pct={m ? Math.round((100 * m.used_bytes) / m.total_bytes) : null} />
        </div>
      </Section>
      <Section title="System">
        <div class="card">
          <div class="kv"><span>Uptime</span><span>{uptime(h.boot)}</span></div>
          <div class="kv"><span>Tailscale</span><StatusLabel status={ts.status} word={ts.word} /></div>
          <div class="kv"><span>Signed in</span><span>{{ yes: 'Yes', no: 'No', unknown: 'Unknown' }[h.tailscale.signed_in]}</span></div>
        </div>
      </Section>
    </>
  );
}
