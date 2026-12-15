/**
 * Navigation: five tabs, each with its own stack of screens, plus at most one open sheet.
 *
 * Android Back must close the sheet, else pop a screen, else return from another tab to Home, and only
 * then leave the app. So the browser history holds exactly one entry per Back step that is possible
 * ("depth"). Entries are only ever added during a tap: Android Chrome skips entries that were added
 * without a user gesture, which would make Back jump out of the app.
 */
import { Store } from './store';

export type Tab = 'home' | 'sessions' | 'projects' | 'services' | 'files';
export const TABS: Tab[] = ['home', 'sessions', 'projects', 'services', 'files'];

export type Screen =
  | { s: 'home' } | { s: 'sessions' } | { s: 'projects' } | { s: 'services' } | { s: 'files' }
  | { s: 'host' } | { s: 'licences' } | { s: 'licence'; id: string }
  | { s: 'project'; id: string } | { s: 'service'; id: string } | { s: 'hidden' } | { s: 'scrollback'; id: string }
  /** seen: the sessions this screen showed before it followed /clear to this one. */
  | { s: 'session'; id: string; seen?: string[] } | { s: 'run'; id: string };

export type Sheet = { s: 'appearance' } | { s: 'addProject' } | { s: 'newSession'; path: string } | { s: 'notifications' } | { s: 'endSession'; id: string }
  | { s: 'allow'; id: string; ask: string }
  | { s: 'quick'; project: string; id?: string } | { s: 'confirmRun'; project: string; command: string } | { s: 'stopRun'; id: string };

export interface NavState {
  tab: Tab;
  stacks: Record<Tab, Screen[]>;
  sheet: Sheet | null;
  /** How the last change moved: used to pick the screen transition. */
  dir: 'push' | 'pop' | 'tab';
}

const initial = (): NavState => ({
  tab: 'home',
  stacks: { home: [{ s: 'home' }], sessions: [{ s: 'sessions' }], projects: [{ s: 'projects' }], services: [{ s: 'services' }], files: [{ s: 'files' }] },
  sheet: null,
  dir: 'tab',
});

export const nav = new Store<NavState>(initial());

/** The number of Back steps the state allows: the Home stack, then the current tab, then the sheet. */
export function depthOf(n: NavState): number {
  const home = n.stacks.home.length - 1;
  const other = n.tab === 'home' ? 0 : 1 + n.stacks[n.tab].length - 1;
  return home + other + (n.sheet ? 1 : 0);
}

export const current = (n: NavState): Screen => { const st = n.stacks[n.tab]; return st[st.length - 1]; };

/** One Back step, applied to the state only. */
function stepBack(n: NavState): NavState {
  if (n.sheet) return { ...n, sheet: null };
  const st = n.stacks[n.tab];
  if (st.length > 1) return { ...n, stacks: { ...n.stacks, [n.tab]: st.slice(0, -1) }, dir: 'pop' };
  if (n.tab !== 'home') return { ...n, tab: 'home', dir: 'tab' };
  return n;
}

// ---- history sync -------------------------------------------------------------------------------
let depth = 0;      // history entries above the base that we own
let ignorePops = 0; // pops we caused ourselves with history.go

/** Make the history depth match the state, adding entries only forward (called from taps). */
function commit(next: NavState) {
  const want = depthOf(next);
  if (want > depth) {
    for (let d = depth + 1; d <= want; d++) history.pushState({ consoleDepth: d }, '');
  } else if (want < depth) {
    ignorePops++;
    history.go(want - depth);
  }
  depth = want;
  nav.set(next);
}

export function startNav() {
  const d = (history.state as { consoleDepth?: number } | null)?.consoleDepth ?? 0;
  if (d > 0) { ignorePops++; history.go(-d); } // a reload starts at Home: drop the old entries
  else history.replaceState({ consoleDepth: 0 }, '');
  depth = 0;
  window.addEventListener('popstate', (e) => {
    if (ignorePops > 0) { ignorePops--; return; }
    const target = (e.state as { consoleDepth?: number } | null)?.consoleDepth ?? 0;
    let n = nav.value;
    // Usually one step; more if the browser went back several entries at once.
    for (let i = 0; i < Math.max(1, depth - target) && depthOf(n) > 0; i++) n = stepBack(n);
    depth = depthOf(n);
    nav.set(n);
  });
}

// ---- actions, all called from taps --------------------------------------------------------------
export function push(screen: Screen) {
  const n = nav.value;
  commit({ ...n, sheet: null, stacks: { ...n.stacks, [n.tab]: [...n.stacks[n.tab], screen] }, dir: 'push' });
}

/** Puts screen in the current one's place: no Back step is added, so it needs no tap. */
export function replace(screen: Screen) {
  const n = nav.value;
  commit({ ...n, stacks: { ...n.stacks, [n.tab]: [...n.stacks[n.tab].slice(0, -1), screen] } });
}

/** Shows tab with screens above its root: where a tapped notification leads, with no tap on the page. */
export function openScreens(tab: Tab, screens: Screen[]) {
  const n = nav.value;
  commit({ ...n, tab, sheet: null, stacks: { ...n.stacks, [tab]: [n.stacks[tab][0], ...screens] }, dir: 'push' });
}

/** Back from the app bar or a sheet's close button: the same as Android Back. */
export function back() {
  if (depth > 0) history.back();
}

export function openSheet(sheet: Sheet) {
  commit({ ...nav.value, sheet });
}

export function closeSheet() {
  if (nav.value.sheet) back();
}

/** Selecting the current tab again pops it to its root; another tab opens where it was left. */
export function selectTab(tab: Tab) {
  const n = nav.value;
  if (tab === n.tab) {
    if (n.stacks[tab].length > 1 || n.sheet) commit({ ...n, sheet: null, stacks: { ...n.stacks, [tab]: n.stacks[tab].slice(0, 1) }, dir: 'pop' });
    return;
  }
  commit({ ...n, tab, sheet: null, dir: 'tab' });
}
