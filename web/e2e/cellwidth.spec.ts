import { test, expect } from '@playwright/test';
import { cells, pieces } from '../src/cellwidth';

// What xterm gives with its graphemes add-on, read back from xterm itself (@xterm/headless 6.0.0,
// writing each between two characters and reading the cursor). The emoji widths are also tmux's,
// measured on the Host.
const XTERM: [string, number][] = [
  ['A', 1], ['abc', 3], ['é', 1], ['é', 1], ['é́', 1], ['が', 2], ['が', 2], ['中', 2], ['한', 2],
  ['✅', 2], ['❤️', 2], ['❤', 1], ['👍', 2], ['👍🏽', 2], ['👨‍👩‍👧', 2], ['👩‍❤️‍👨', 2], ['🇯🇵', 2], ['⚠️', 2], ['⚠', 1], ['1️⃣', 2],
  ['😀', 2], ['🚀', 2], ['कऺ', 1], ['­', 1], ['​', 1], ['ᅠ', 1],
  // Claude's own symbols and box drawing stay one cell.
  ['⏺', 1], ['✻', 1], ['⏵', 1], ['⎿', 1], ['❯', 1], ['●', 1], ['─', 1], ['│', 1], ['█', 1], ['…', 1],
  ['a✅b', 4], ['[❤️]', 4],
];

test('a text takes the cells xterm gives it', () => {
  const wrong = XTERM.filter(([s, w]) => cells(s) !== w).map(([s, w]) => `${JSON.stringify(s)}: ${cells(s)}, xterm ${w}`);
  expect(wrong).toEqual([]);
});

test('a control character takes no cell', () => {
  expect([cells('\u0007'), cells('\u007f'), cells('\u0085'), cells('\u009f')]).toEqual([0, 0, 0, 0]);
});

// Used where the browser cannot split text into graphemes itself (no Intl.Segmenter).
test('a text splits into the pieces the terminal draws as one', () => {
  const whole = ['a', '❤️', '👍🏽', '🇯🇵', 'e\u0301', '\u304b\u3099', '1\uFE0F\u20E3', '👨‍👩‍👧', '👩‍❤️‍👨', '✅', '\u0085', 'x'];
  expect(pieces(whole.join(''))).toEqual(whole);
});
