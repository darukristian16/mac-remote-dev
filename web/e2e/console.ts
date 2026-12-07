// Starts the built Console executable in loopback dev mode, with every external program replaced by
// a fake (cmd/fakeprog) that records its arguments in the fakes folder, and with a temporary home
// folder and config file, so a test never sees the real ~/dev/projects.
import { spawn, execFileSync, type ChildProcess } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';

const ROOT = resolve(import.meta.dirname, '../..');
const BIN = join(ROOT, 'bin/console');
const FAKEPROG = join(ROOT, 'bin/fakeprog');

export interface RunningConsole {
  url: string;
  fakes: string;
  /** The owner's home folder (~) this Console sees: a temporary folder, empty at start. */
  home: string;
  /** The central config file, outside home. */
  config: string;
  stop(): Promise<void>;
  /** Starts the Console again on the same address, home and config (after stop). */
  restart(): Promise<void>;
}

function launch(addr: string, fakes: string, home: string, config: string): Promise<{ proc: ChildProcess; url: string }> {
  return new Promise((ok, fail) => {
    const proc = spawn(BIN, ['--dev-listen', addr, '--dev-device', 'phone', '--allow', 'laptop,phone',
      '--bin-dir', fakes, '--heartbeat', '500ms', '--home', home, '--config', config], { stdio: ['ignore', 'pipe', 'pipe'] });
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
  const home = mkdtempSync(join(tmpdir(), 'console-home-'));
  const config = join(mkdtempSync(join(tmpdir(), 'console-config-')), 'config.json');
  let { proc, url } = await launch('127.0.0.1:0', fakes, home, config);
  const addr = url.replace('http://', '');
  const stop = () => new Promise<void>((done) => {
    if (proc.exitCode !== null) return done();
    proc.removeAllListeners('exit');
    proc.on('exit', () => done());
    proc.kill('SIGTERM');
  });
  return {
    url, fakes, home, config, stop,
    async restart() { ({ proc } = await launch(addr, fakes, home, config)); },
  };
}

export function cleanup(c: RunningConsole) {
  rmSync(c.fakes, { recursive: true, force: true });
  rmSync(c.home, { recursive: true, force: true });
  rmSync(dirname(c.config), { recursive: true, force: true });
}
