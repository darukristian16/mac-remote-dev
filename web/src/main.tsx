import { render } from 'preact';
import { useEffect, useRef } from 'preact/hooks';
import './ui/tokens.css';
import './ui/ui.css';
import { Shell } from './ui/Shell';
import { AppearanceSheet, renderScreen, screenKey } from './screens';
import { AddProjectSheet } from './projects';
import { AllowSheet } from './ask';
import { useUnread } from './home';
import { ConfirmRunSheet, QuickSheet, StopRunSheet } from './quick';
import { NotificationsSheet, startNotify } from './notify';
import { EndSessionSheet, NewSessionSheet, sessionList, useSessions } from './sessions';
import { current, nav, startNav, type Sheet } from './nav';
import { connect } from './api';
import { useStore } from './store';
import { startTheme } from './theme';

function App() {
  const n = useStore(nav);
  // The Sessions tab counts the sessions that need the owner; the Home tab, everything that does.
  useSessions();
  const needs = useStore(sessionList)?.filter((x) => x.status === 'needs_you').length ?? 0;
  const home = useUnread();
  const s = current(n);
  const depth = n.stacks[n.tab].length;

  // Each tab keeps its scroll position per screen.
  const scrolls = useRef(new Map<string, number>());
  const key = screenKey(n.tab, depth, s);
  const prev = useRef(key);
  if (prev.current !== key) {
    scrolls.current.set(prev.current, window.scrollY);
    prev.current = key;
  }
  useEffect(() => { window.scrollTo(0, n.dir === 'push' ? 0 : scrolls.current.get(key) ?? 0); }, [key]);

  // A sheet stays mounted while it plays its closing motion.
  const lastSheet = useRef<Sheet | null>(null);
  if (n.sheet) lastSheet.current = n.sheet;
  const ls = lastSheet.current;
  // A sheet of the Quick commands starts afresh each time it opens, with what it was opened for.
  const opens = useRef({ seq: 0, was: false });
  if (n.sheet && !opens.current.was) opens.current.seq++;
  opens.current.was = !!n.sheet;
  const seq = opens.current.seq;
  const sheet = ls?.s === 'appearance' ? <AppearanceSheet open={!!n.sheet} />
    : ls?.s === 'notifications' ? <NotificationsSheet open={!!n.sheet} />
    : ls?.s === 'addProject' ? <AddProjectSheet open={!!n.sheet} />
    : ls?.s === 'newSession' ? <NewSessionSheet open={!!n.sheet} path={ls.path} />
    : ls?.s === 'endSession' ? <EndSessionSheet open={!!n.sheet} id={ls.id} />
    : ls?.s === 'allow' ? <AllowSheet open={!!n.sheet} id={ls.id} ask={ls.ask} />
    : ls?.s === 'quick' ? <QuickSheet key={seq} open={!!n.sheet} project={ls.project} id={ls.id} />
    : ls?.s === 'confirmRun' ? <ConfirmRunSheet key={seq} open={!!n.sheet} project={ls.project} command={ls.command} />
    : ls?.s === 'stopRun' ? <StopRunSheet key={seq} open={!!n.sheet} id={ls.id} /> : null;

  return (
    <Shell tab={n.tab} screenKey={key} dir={n.dir} sheet={sheet} badges={{ sessions: needs, home }}>
      {renderScreen(s)}
    </Shell>
  );
}

startTheme();
startNav();
startNotify();
connect();
render(<App />, document.getElementById('app')!);
