/**
 * A container's live log: follows the newest line until the owner scrolls up, then offers the way
 * back. The text is whatever runs in the container wrote, so it is only ever shown as text.
 */
import { ArrowDown } from 'lucide-preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { FieldError } from './ui/Field';
import { Icon } from './ui/Icon';
import { Section } from './ui/Page';
import { SkeletonRows } from './ui/SkeletonRows';

/** What the Host sends: Docker's own time for the line, and the line. */
interface Sent { t: string; s: string }
interface Line { n: number; at: string; s: string }

/** Lines kept on the page; older ones go, or a chatty container would fill the Phone. */
const KEEP = 1500;

const time = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' });

export function Logs({ id, up }: { id: string; up: boolean }) {
  const [lines, setLines] = useState<Line[] | null>(null);
  const [ended, setEnded] = useState(false);
  const [err, setErr] = useState('');
  const [away, setAway] = useState(false); // scrolled up: no longer following
  const [opening, setOpening] = useState(0);
  const last = useRef(''); // the time of the newest line: where a new stream goes on from
  const count = useRef(0);
  const box = useRef<HTMLDivElement>(null);
  const top = useRef(0);
  const follow = useRef(true);

  useEffect(() => {
    const since = last.current ? `?since=${encodeURIComponent(last.current)}` : '';
    const es = new EventSource(`/api/services/${encodeURIComponent(id)}/logs${since}`);
    setEnded(false);
    es.onopen = () => setLines((l) => l ?? []);
    es.addEventListener('lines', (e) => {
      const sent = JSON.parse((e as MessageEvent).data) as Sent[];
      setErr('');
      last.current = sent[sent.length - 1].t;
      const add = sent.map((x) => ({ n: count.current++, at: time.format(new Date(x.t)), s: x.s }));
      // While someone reads further up, the oldest stay longer: dropping them slides the text.
      setLines((l) => [...(l ?? []), ...add].slice(follow.current ? -KEEP : -KEEP * 3));
    });
    es.addEventListener('end', () => { es.close(); setErr(''); setLines((l) => l ?? []); setEnded(true); });
    es.addEventListener('fail', (e) => { es.close(); setErr((JSON.parse((e as MessageEvent).data) as { error: string }).error); });
    // A dropped connection is retried by the browser, from the last line; a refusal is not.
    es.onerror = () => { if (es.readyState === EventSource.CLOSED) setErr('The log could not be opened.'); };
    return () => es.close();
  }, [id, opening]);

  // What failed may pass (a Console just started, Docker restarting): try again while the screen is open.
  useEffect(() => {
    if (!err) return;
    // The old reason goes with the retry: one that works may have nothing to say for a long time.
    const t = setTimeout(() => { setErr(''); setOpening((n) => n + 1); }, 5000);
    return () => clearTimeout(t);
  }, [err]);

  // The container is up again after its log ended: go on. A moment later, for one that keeps restarting.
  useEffect(() => {
    if (!up || !ended) return;
    const t = setTimeout(() => setOpening((n) => n + 1), 2000);
    return () => clearTimeout(t);
  }, [up, ended]);

  const toEnd = () => {
    const el = box.current;
    if (el) el.scrollTop = el.scrollHeight;
  };
  useLayoutEffect(() => { if (follow.current) toEnd(); }, [lines]);

  const onScroll = () => {
    const el = box.current!;
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 8) {
      follow.current = true;
      setAway(false);
    } else if (el.scrollTop < top.current - 1) {
      // Only the owner scrolls up: lines arriving below leave the box short of the end for a moment.
      follow.current = false;
      setAway(true);
    }
    top.current = el.scrollTop;
  };

  return (
    <Section title="Logs" action={<span class="meta">{!up ? 'Not running' : err ? '' : away ? 'Scrolled up' : 'Following'}</span>}>
      {err && <FieldError reason={err} />}
      {lines === null ? (!err && <SkeletonRows rows={3} />) : (
        <div class="logs">
          <div class="logs-box" ref={box} onScroll={onScroll} tabIndex={0} role="log" aria-label="Logs" aria-live="off">
            {lines.length === 0 ? <p class="meta">No log lines yet.</p>
              : lines.map((l) => <div key={l.n}><span class="logs-at">{l.at}</span> {l.s}</div>)}
          </div>
          {away && (
            <button type="button" class="btn btn-primary logs-live"
              onClick={() => { follow.current = true; setAway(false); toEnd(); }}>
              <Icon of={ArrowDown} />Live
            </button>
          )}
        </div>
      )}
    </Section>
  );
}
