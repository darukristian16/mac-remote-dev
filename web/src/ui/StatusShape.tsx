/**
 * The four status shapes (DESIGN.md: Status): a custom SVG set, 14px, coloured shape beside a word in
 * --text. Never colour alone, never a text glyph.
 */
export type Status = 'running' | 'attention' | 'failed' | 'stopped';

const SHAPES: Record<Status, preact.JSX.Element> = {
  running: <circle cx="7" cy="7" r="7" />,
  attention: <path d="M7 .6 14 13.2H0z" />,
  failed: (
    <path
      fill-rule="evenodd"
      d="M4.1 0h5.8L14 4.1v5.8L9.9 14H4.1L0 9.9V4.1zM4.2 5.6 5.6 4.2 7 5.6l1.4-1.4 1.4 1.4L8.4 7l1.4 1.4-1.4 1.4L7 8.4 5.6 9.8 4.2 8.4 5.6 7z"
    />
  ),
  stopped: <circle cx="7" cy="7" r="6" fill="none" stroke-width="2" />,
};

/** The bare shape. Pass `pulse` once when the status changed while on screen. */
export function StatusShape({ status, pulse }: { status: Status; pulse?: boolean }) {
  return (
    <svg class={`status status-${status}${pulse ? ' status-pulse' : ''}`} viewBox="0 0 14 14" aria-hidden="true">
      {SHAPES[status]}
    </svg>
  );
}

/** Shape and word together: the way a status is shown in rows and headers. */
export function StatusLabel({ status, word, pulse }: { status: Status; word: string; pulse?: boolean }) {
  return (
    <span class="status-label">
      <StatusShape status={status} pulse={pulse} />
      <span>{word}</span>
    </span>
  );
}

/**
 * The pilot light: the brand mark meaning "the Host is alive" (DESIGN.md: Identity). Not a status:
 * it sits in the wordmark and Home's Host pill.
 */
export function PilotLight() {
  return <span class="pilot" aria-hidden="true" />;
}
