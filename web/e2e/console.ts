// Starts the built Console executable in loopback dev mode, with every external program replaced by
// a fake (cmd/fakeprog) that records its arguments in the fakes folder.
import { spawn, execFileSync, type ChildProcess } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const ROOT = resolve(import.meta.dirname, '../..');
const BIN = join(ROOT, 'bin/console');
const FAKEPROG = join(ROOT, 'bin/fakeprog');

export interface RunningConsole {
  url: string;
  fakes: string;
  stop(): Promise<void>;
  /** Starts the Console again on the same address (after stop). */
  restart(): Promise<void>;
}

function launch(addr: string, fakes: string): Promise<{ proc: ChildProcess; url: string }> {
  return new Promise((ok, fail) => {
    const proc = spawn(BIN, ['--dev-listen', addr, '--dev-device', 'phone', '--allow', 'laptop,phone',
      '--bin-dir', fakes, '--heartbeat', '500ms'], { stdio: ['ignore', 'pipe', 'pipe'] });
    let out = '';
    const timer = setTimeout(() => fail(new Error('console did not start:\n' + out)), 10_000);
    proc.stderr!.on('data', (b: Buffer) => {
      out += b.toString();
      const m = out.match(/dev mode: (http:\/\/[\d.:]+)/);
      if (m) { clearTimeout(timer); ok({ proc, url: m[1] }); }
    });
    proc.on('exit', (code) => { clearTimeout(timer); fail(new Error(`console exited ${code}:\n${out}`)); });
  });
}

export async function startConsole(): Promise<RunningConsole> {
  const fakes = mkdtempSync(join(tmpdir(), 'console-fakes-'));
  execFileSync(join(import.meta.dirname, 'fakes.sh'), [FAKEPROG, fakes]);
  let { proc, url } = await launch('127.0.0.1:0', fakes);
  const addr = url.replace('http://', '');
  const stop = () => new Promise<void>((done) => {
    if (proc.exitCode !== null) return done();
    proc.removeAllListeners('exit');
    proc.on('exit', () => done());
    proc.kill('SIGTERM');
  });
  return {
    url, fakes, stop,
    async restart() { ({ proc } = await launch(addr, fakes)); },
  };
}

export function cleanup(c: RunningConsole) {
  rmSync(c.fakes, { recursive: true, force: true });
}
