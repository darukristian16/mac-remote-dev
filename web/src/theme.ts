/** The owner's theme choice: follow the phone (default), or always dark, or always light. */
import { Store } from './store';

export type ThemeChoice = 'auto' | 'dark' | 'light';
const KEY = 'console.theme';

function read(): ThemeChoice {
  try { const v = localStorage.getItem(KEY); return v === 'dark' || v === 'light' ? v : 'auto'; } catch { return 'auto'; }
}

export const theme = new Store<ThemeChoice>(read());

const BG = { dark: '#0e0f12', light: '#f4f5f8' } as const; // --bg of each theme, for the address bar

function apply(t: ThemeChoice) {
  const root = document.documentElement;
  if (t === 'auto') delete root.dataset.theme; else root.dataset.theme = t;
  // The two theme-color tags follow the phone; an override makes both say the chosen colour.
  for (const m of document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')) {
    const own = m.media.includes('light') ? BG.light : BG.dark;
    m.content = t === 'auto' ? own : BG[t];
  }
}

export function setTheme(t: ThemeChoice) {
  try { if (t === 'auto') localStorage.removeItem(KEY); else localStorage.setItem(KEY, t); } catch { /* private mode */ }
  theme.set(t);
  apply(t);
}

export function startTheme() { apply(theme.value); }
