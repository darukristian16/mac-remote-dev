// How many cells the terminal gives a piece of text, so Scrollback counts as the Terminal screen
// does. Both use xterm's graphemes add-on, which counts as tmux does: an emoji is two cells, however
// many code points make it. (xterm's own table is old and gives most emoji one, so the glyph, two
// cells wide, painted over what followed.) The add-on has no call for a text's width, so its width
// rules are taken as it registers them with a terminal, and added up the way xterm does.
import { UnicodeGraphemesAddon } from '@xterm/addon-unicode-graphemes';
import type { Terminal } from '@xterm/xterm';

/** What the add-on says about a code point after another: bit 0, joins it; bits 1-2, the width. */
type Provider = { version: string; charProperties: (codepoint: number, preceding: number) => number };

const registered: Provider[] = [];
new UnicodeGraphemesAddon().activate({
  unicode: { activeVersion: '6', versions: [], register: (p: Provider) => registered.push(p) },
} as unknown as Terminal);
const graphemes = registered.find((p) => p.version === '15-graphemes')!;

const control = (cp: number) => cp < 0x20 || (cp >= 0x7f && cp <= 0x9f);

/** s as the pieces the terminal draws as one: each code point with those that join it. */
export function pieces(s: string): string[] {
  const out: string[] = [];
  let before = 0;
  for (const c of s) {
    const cp = c.codePointAt(0)!;
    const p = control(cp) ? 0 : graphemes.charProperties(cp, before);
    if (p & 1 && out.length) out[out.length - 1] += c;
    else out.push(c);
    before = p;
  }
  return out;
}

/** The cells the terminal gives s. A control character takes none. */
export function cells(s: string): number {
  let n = 0, before = 0;
  for (const c of s) {
    const cp = c.codePointAt(0)!;
    if (control(cp)) {
      before = 0;
      continue;
    }
    const p = graphemes.charProperties(cp, before);
    // A code point that joins the one before widens that one's cells, not the text's by its own.
    n += ((p >> 1) & 3) - (p & 1 ? (before >> 1) & 3 : 0);
    before = p;
  }
  return n;
}
