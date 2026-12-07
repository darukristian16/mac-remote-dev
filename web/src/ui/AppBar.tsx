import type { ComponentChildren } from 'preact';
import { ArrowLeft } from 'lucide-preact';
import { Icon } from './Icon';
import { back } from '../nav';

/**
 * A screen's app bar. Root screens show a 28px page title; pushed screens a Back button and an 18px
 * title with an optional line under it. `actions` sit at the right (e.g. Home's Host pill).
 */
export function AppBar({ title, sub, pushed, actions }: { title: string; sub?: string; pushed?: boolean; actions?: ComponentChildren }) {
  return (
    <header class={`appbar${pushed ? ' appbar-pushed' : ''}`}>
      {pushed && (
        <button type="button" class="iconbtn" onClick={back} aria-label="Back">
          <Icon of={ArrowLeft} size="bar" />
        </button>
      )}
      <div class="appbar-text">
        <h1 class="appbar-title ellip">{title}</h1>
        {sub && <p class="appbar-sub ellip">{sub}</p>}
      </div>
      {actions}
    </header>
  );
}
