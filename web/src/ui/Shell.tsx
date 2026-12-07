import type { ComponentChildren } from 'preact';
import type { LucideIcon } from 'lucide-preact';
import { Boxes, Folder, FolderGit2, House } from 'lucide-preact';
import { Icon } from './Icon';
import { PilotLight } from './StatusShape';
import { selectTab, type Tab } from '../nav';

const TABS: { tab: Tab; label: string; icon: LucideIcon }[] = [
  { tab: 'home', label: 'Home', icon: House },
  { tab: 'projects', label: 'Projects', icon: FolderGit2 },
  { tab: 'services', label: 'Services', icon: Boxes },
  { tab: 'files', label: 'Files', icon: Folder },
];

/** The four sections: a bottom tab bar on the Phone, a left rail with the wordmark at Laptop width. */
export function TabBar({ tab }: { tab: Tab }) {
  return (
    <nav class="tabbar" aria-label="Sections">
      <div class="wordmark"><PilotLight />console</div>
      {TABS.map((t) => (
        <button type="button" key={t.tab} class="tab" aria-current={t.tab === tab ? 'page' : undefined} onClick={() => selectTab(t.tab)}>
          <span class="tab-ind"><Icon of={t.icon} size="bar" /></span>
          <span class="tab-label">{t.label}</span>
        </button>
      ))}
    </nav>
  );
}

/** The page holder: the current screen, the sections, and the layer for a sheet. */
export function Shell({ tab, screenKey, dir, children, sheet }: {
  tab: Tab; screenKey: string; dir: 'push' | 'pop' | 'tab'; children: ComponentChildren; sheet?: ComponentChildren;
}) {
  return (
    <>
      <div class={`screen screen-${dir}`} key={screenKey}>{children}</div>
      <TabBar tab={tab} />
      {sheet}
    </>
  );
}
