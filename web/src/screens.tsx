/**
 * The screens of this slice. Root screens of Projects, Services and Files are empty until their
 * slices land; Home has the Host pill, which opens the Host screen (settings and licences for now).
 */
import type { ComponentChildren } from 'preact';
import type { LucideIcon } from 'lucide-preact';
import { useEffect, useState } from 'preact/hooks';
import { Boxes, ChevronRight, Folder, FolderGit2, House, Monitor, Moon, Palette, Scale, Sun } from 'lucide-preact';
import { AppBar } from './ui/AppBar';
import { Icon } from './ui/Icon';
import { SkeletonRows } from './ui/SkeletonRows';
import { PilotLight, StatusLabel } from './ui/StatusShape';
import { UnreachableBanner } from './ui/UnreachableBanner';
import { Sheet } from './ui/Sheet';
import { getText, hostInfo, link } from './api';
import { openSheet, push, type Screen } from './nav';
import { useStore } from './store';
import { setTheme, theme, type ThemeChoice } from './theme';

/** A screen: app bar, the unreachable banner, then skeleton rows until the Host has answered once. */
function Page({ bar, children }: { bar: ComponentChildren; children: ComponentChildren }) {
  const info = useStore(hostInfo);
  return (
    <>
      {bar}
      <main>
        <UnreachableBanner />
        {info ? children : <SkeletonRows />}
      </main>
    </>
  );
}

function Section({ title, children }: { title?: string; children: ComponentChildren }) {
  return (
    <section class="section">
      {title && <div class="section-head"><h2>{title}</h2></div>}
      {children}
    </section>
  );
}

function Empty({ icon, title, body }: { icon: LucideIcon; title: string; body: string }) {
  return (
    <Section>
      <div class="card empty">
        <span class="empty-ic"><Icon of={icon} size="bar" /></span>
        <h2>{title}</h2>
        <p>{body}</p>
      </div>
    </Section>
  );
}

function NavRow({ icon, title, value, onClick }: { icon: LucideIcon; title: string; value?: string; onClick: () => void }) {
  return (
    <div class="row">
      <button type="button" class="row-main" onClick={onClick}>
        <span class="row-lead"><Icon of={icon} /></span>
        <span class="row-text"><span class="row-title">{title}</span></span>
        {value && <span class="row-value">{value}</span>}
        <Icon of={ChevronRight} class="row-chev" />
      </button>
    </div>
  );
}

// ---- Home ---------------------------------------------------------------------------------------
function HostPill() {
  const l = useStore(link);
  return (
    <button type="button" class="pill" onClick={() => push({ s: 'host' })}
      aria-label={`Host: ${l === 'unreachable' ? 'Unreachable' : l === 'connecting' ? 'Connecting' : 'OK'}`}>
      {l === 'unreachable' ? <StatusLabel status="failed" word="Unreachable" />
        : l === 'connecting' ? <><span class="spin spin-sm" aria-hidden="true" />Connecting</>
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

function Projects() {
  return (
    <Page bar={<AppBar title="Projects" />}>
      <Empty icon={FolderGit2} title="No Projects listed yet" body="Every repo in ~/dev/projects will be listed here, with its Remote Control." />
    </Page>
  );
}

function Services() {
  return (
    <Page bar={<AppBar title="Services" />}>
      <Empty icon={Boxes} title="No Services listed yet" body="Containers, grouped by Compose project, and dev servers will be listed here." />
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
  return (
    <Page bar={<AppBar pushed title="Host" sub={info?.name} />}>
      <Section>
        <div class="card">
          <div class="kv"><span>Host</span><span class="mono">{info?.name}</span></div>
          <div class="kv"><span>Console</span><span class="mono">{info?.version}</span></div>
          <div class="kv"><span>Opened from</span><span class="mono">{info?.device}</span></div>
        </div>
      </Section>
      <Section title="This device">
        <div class="list">
          <NavRow icon={Palette} title="Appearance" value={THEME_WORD[t]} onClick={() => openSheet({ s: 'appearance' })} />
          <NavRow icon={Scale} title="Licences" onClick={() => push({ s: 'licences' })} />
        </div>
      </Section>
    </Page>
  );
}

const LICENCES = [
  { id: 'ibm-plex', name: 'IBM Plex', licence: 'SIL Open Font License 1.1', file: '/licenses/OFL-IBM-Plex.txt' },
  { id: 'lucide', name: 'Lucide', licence: 'ISC License', file: '/licenses/ISC-Lucide.txt' },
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
    case 'projects': return <Projects />;
    case 'services': return <Services />;
    case 'files': return <Files />;
    case 'host': return <Host />;
    case 'licences': return <Licences />;
    case 'licence': return <Licence id={s.id} />;
  }
}

export function screenKey(tab: string, depth: number, s: Screen): string {
  return `${tab}/${depth}/${s.s}${'id' in s ? ':' + s.id : ''}`;
}
