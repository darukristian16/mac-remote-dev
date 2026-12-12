import type { ComponentChildren } from 'preact';
import type { LucideIcon } from 'lucide-preact';
import { Boxes, Folder, FolderGit2, House, SquareTerminal } from 'lucide-preact';
import { Icon } from './Icon';
import { PilotLight, StatusShape } from './StatusShape';
import { ToastHost } from './Toast';
import { selectTab, type Tab } from '../nav';

const TABS: { tab: Tab; label: string; icon: LucideIcon }[] = [
  { tab: 'home', label: 'Home', icon: House },
  { tab: 'sessions', label: 'Sessions', icon: SquareTerminal },
  { tab: 'projects', label: 'Projects', icon: FolderGit2 },
  { tab: 'services', label: 'Services', icon: Boxes },
  { tab: 'files', label: 'Files', icon: Folder },
];

/** What waits on the owner in a section: a count beside its tab, with the attention shape. */
export type Badges = Partial<Record<Tab, number>>;

/**
 * The five sections: a bottom tab bar on the Phone, a left rail with the wordmark at Laptop width.
 * A tab's badge is a bare count (DESIGN.md: Status), said in words to a screen reader.
 */
export function TabBar({ tab, badges }: { tab: Tab; badges?: Badges }) {
  return (
    <nav class="tabbar" aria-label="Sections">
      <div class="wordmark"><PilotLight />console</div>
      {TABS.map((t) => (
        <button type="button" key={t.tab} class="tab" aria-current={t.tab === tab ? 'page' : undefined} onClick={() => selectTab(t.tab)}>
          <span class="tab-ind"><Icon of={t.icon} size="bar" /></span>
          <span class="tab-label">{t.label}</span>
          {!!badges?.[t.tab] && (
            <span class="tab-badge">
              <StatusShape status="attention" />
              <span aria-hidden="true">{badges[t.tab]}</span>
              <span class="sr">{`${badges[t.tab]} need${badges[t.tab] === 1 ? 's' : ''} you`}</span>
            </span>
          )}
        </button>
      ))}
    </nav>
  );
}

/** The page holder: the current screen, the sections, and the layer for a sheet. */
export function Shell({ tab, screenKey, dir, children, sheet, badges }: {
  tab: Tab; screenKey: string; dir: 'push' | 'pop' | 'tab'; children: ComponentChildren; sheet?: ComponentChildren; badges?: Badges;
}) {
  return (
    <>
      <div class={`screen screen-${dir}`} key={screenKey}>{children}</div>
      <TabBar tab={tab} badges={badges} />
      <ToastHost />
      {sheet}
    </>
  );
}
