import { test, expect } from '@playwright/test';
import { cells } from '../src/cellwidth';

// What xterm's own table (its Unicode "6", the one the Terminal screen uses) gives, read from xterm
// itself (scripts/gen-cellwidth.mjs). Includes the edges of its ranges and the characters the
// current Unicode data would count differently: C1 controls, Hangul jamo, the soft hyphen, Arabic
// signs, and the emoji pieces that take a cell each.
const XTERM: [number, 0 | 1 | 2][] = [
  [0x1f, 0], [0x20, 1], [0x41, 1], [0x7e, 1], [0x7f, 0], [0x85, 0], [0x9f, 0], [0xa0, 1], [0xad, 1], [0xe9, 1],
  [0x2ff, 1], [0x300, 0], [0x36f, 0], [0x370, 1], [0x483, 0], [0x604, 1], [0x605, 1], [0x616, 1], [0x61c, 1],
  [0x200b, 0], [0x200d, 0], [0x200e, 0], [0x2060, 0], [0x20e3, 0], [0x2329, 2], [0x2764, 1], [0x302e, 0],
  [0x3042, 2], [0x3099, 0], [0x1100, 2], [0x115f, 2], [0x1160, 0], [0x11a7, 0], [0x11ff, 0], [0x2e80, 2],
  [0xa4cf, 2], [0xac00, 2], [0xd7a3, 2], [0xf900, 2], [0xfe0f, 0], [0xfe30, 2], [0xff01, 2], [0xffe6, 2],
  [0x1f1ef, 1], [0x1f3fd, 1], [0x1f44d, 1], [0x1f468, 1], [0x1f600, 1], [0x20000, 2], [0x2fffd, 2],
  [0x30000, 2], [0xe0001, 0], [0xe0100, 0],
];

test('the cell table gives what xterm gives', () => {
  const wrong = XTERM.filter(([cp, w]) => cells(cp) !== w).map(([cp, w]) => `U+${cp.toString(16)}: ${cells(cp)}, xterm ${w}`);
  expect(wrong).toEqual([]);
});
