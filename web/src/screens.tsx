/**
 * The screens of this slice. Projects live in projects.tsx, the Sessions board in sessions.tsx; the root screen of Files is
 * empty until its slice lands; Home has the Host pill, which opens the Host screen (settings and licences for now).
 */
import type { LucideIcon } from 'lucide-preact';
import { useEffect, useState } from 'preact/hooks';
import { Bell, ChevronRight, Folder, House, Monitor, Moon, Palette, Scale, Sun } from 'lucide-preact';
import { AppBar } from './ui/AppBar';
import { Icon } from './ui/Icon';
import { Empty, NavRow, Page, Section } from './ui/Page';
import { SkeletonRows } from './ui/SkeletonRows';
import { PilotLight, StatusLabel } from './ui/StatusShape';
import { Sheet } from './ui/Sheet';
import { HiddenProjects, ProjectScreen, Projects } from './projects';
import { RunScreen } from './quick';
import { ServiceScreen, Services } from './services';
import { ScrollbackScreen, SessionScreen, SessionsBoard } from './sessions';
import { getText, hostInfo, link } from './api';
import { openSheet, push, type Screen } from './nav';
import { HealthSections, useHealth } from './health';
import { notify, NOTIFY_WORD } from './notify';
import { useStore } from './store';
import { setTheme, theme, type ThemeChoice } from './theme';

// ---- Home ---------------------------------------------------------------------------------------
function HostPill() {
  const l = useStore(link);
  const warn = useHealth()?.warnings[0];
  const word = l === 'unreachable' ? 'Unreachable' : l === 'connecting' ? 'Connecting' : warn ? warn.word : 'OK';
  return (
    <button type="button" class="pill" onClick={() => push({ s: 'host' })} aria-label={`Host: ${word}`}>
      {l === 'unreachable' ? <StatusLabel status="failed" word="Unreachable" />
        : l === 'connecting' ? <><span class="spin spin-sm" aria-hidden="true" />Connecting</>
        : warn ? <StatusLabel status="attention" word={warn.word} />
        : <><PilotLight />Host OK</>}
    </button>
  );
}

function Home() {
  return (
    <Page bar={<AppBar title="Home" actions={<HostPill />} />}>
      <Empty icon={House} title="Nothing to show yet" body="What needs you, Pinned projects and recent Quick commands will appear here." />
    </Page>
  );
}

function Files() {
  return (
    <Page bar={<AppBar title="Files" />}>
      <Empty icon={Folder} title="Nothing to browse yet" body="Every folder under ~ will be browsable here." />
    </Page>
  );
}

// ---- Host ---------------------------------------------------------------------------------------
const THEME_WORD: Record<ThemeChoice, string> = { auto: 'Auto', dark: 'Dark', light: 'Light' };

function Host() {
  const info = useStore(hostInfo);
  const t = useStore(theme);
  const n = useStore(notify);
  return (
    <Page bar={<AppBar pushed title="Host health" sub={info?.name} />}>
      <HealthSections />
      <Section title="Console">
        <div class="card">
          <div class="kv"><span>Host</span><span class="mono">{info?.name}</span></div>
          <div class="kv"><span>Console</span><span class="mono">{info?.version}</span></div>
          <div class="kv"><span>Opened from</span><span class="mono">{info?.device}</span></div>
        </div>
      </Section>
      <Section title="This device">
        <div class="list">
          <NavRow icon={Palette} title="Appearance" value={THEME_WORD[t]} onClick={() => openSheet({ s: 'appearance' })} />
          <NavRow icon={Bell} title="Notifications" value={NOTIFY_WORD[n]} onClick={() => openSheet({ s: 'notifications' })} />
          <NavRow icon={Scale} title="Licences" onClick={() => push({ s: 'licences' })} />
        </div>
      </Section>
    </Page>
  );
}

const LICENCES = [
  { id: 'ibm-plex', name: 'IBM Plex', licence: 'SIL Open Font License 1.1', file: '/licenses/OFL-IBM-Plex.txt' },
  { id: 'lucide', name: 'Lucide', licence: 'ISC License', file: '/licenses/ISC-Lucide.txt' },
  { id: 'xterm', name: 'xterm.js', licence: 'MIT License', file: '/licenses/MIT-xterm.js.txt' },
  { id: 'noto-sans-symbols-2', name: 'Noto Sans Symbols 2', licence: 'SIL Open Font License 1.1', file: '/licenses/OFL-Noto-Sans-Symbols-2.txt' },
];

function Licences() {
  return (
    <Page bar={<AppBar pushed title="Licences" />}>
      <Section>
        <div class="list">
          {LICENCES.map((l) => (
            <div class="row" key={l.id}>
              <button type="button" class="row-main" onClick={() => push({ s: 'licence', id: l.id })}>
                <span class="row-text"><span class="row-title">{l.name}</span><span class="row-meta">{l.licence}</span></span>
                <Icon of={ChevronRight} class="row-chev" />
              </button>
            </div>
          ))}
        </div>
      </Section>
    </Page>
  );
}

function Licence({ id }: { id: string }) {
  const l = LICENCES.find((x) => x.id === id)!;
  const [text, setText] = useState<string | null>(null);
  const [err, setErr] = useState('');
  useEffect(() => { getText(l.file).then(setText, (e: Error) => setErr(e.message)); }, [l.file]);
  return (
    <Page bar={<AppBar pushed title={l.name} sub={l.licence} />}>
      {err ? <Section><p class="card">{err}</p></Section>
        : text === null ? <SkeletonRows rows={4} />
        : <Section><pre class="prose">{text}</pre></Section>}
    </Page>
  );
}

// ---- sheets -------------------------------------------------------------------------------------
const CHOICES: { v: ThemeChoice; icon: LucideIcon }[] = [{ v: 'auto', icon: Monitor }, { v: 'dark', icon: Moon }, { v: 'light', icon: Sun }];

export function AppearanceSheet({ open }: { open: boolean }) {
  const t = useStore(theme);
  return (
    <Sheet title="Appearance" open={open}>
      <div class="seg" role="group" aria-label="Theme">
        {CHOICES.map((c) => (
          <button type="button" key={c.v} aria-pressed={t === c.v} onClick={() => setTheme(c.v)}>
            <Icon of={c.icon} />{THEME_WORD[c.v]}
          </button>
        ))}
      </div>
      <p class="meta">Auto follows this device's light or dark setting. The choice is kept on this device only.</p>
    </Sheet>
  );
}

export function renderScreen(s: Screen) {
  switch (s.s) {
    case 'home': return <Home />;
    case 'sessions': return <SessionsBoard />;
    case 'projects': return <Projects />;
    case 'services': return <Services />;
    case 'files': return <Files />;
    case 'host': return <Host />;
    case 'licences': return <Licences />;
    case 'licence': return <Licence id={s.id} />;
    case 'service': return <ServiceScreen id={s.id} />;
    case 'project': return <ProjectScreen id={s.id} />;
    case 'hidden': return <HiddenProjects />;
    case 'session': return <SessionScreen id={s.id} seen={s.seen} />;
    case 'scrollback': return <ScrollbackScreen id={s.id} />;
    case 'run': return <RunScreen id={s.id} />;
  }
}

export function screenKey(tab: string, depth: number, s: Screen): string {
  return `${tab}/${depth}/${s.s}${'id' in s ? ':' + s.id : ''}`;
}
