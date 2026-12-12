/**
 * The pieces every screen is built from: the screen holder, a section, the empty state and a row
 * that opens another screen.
 */
import type { ComponentChildren } from 'preact';
import type { LucideIcon } from 'lucide-preact';
import { ChevronRight } from 'lucide-preact';
import { Icon } from './Icon';
import { SkeletonRows } from './SkeletonRows';
import { UnreachableBanner } from './UnreachableBanner';
import { hostInfo } from '../api';
import { useStore } from '../store';

/**
 * A screen: app bar, the unreachable banner, then skeleton rows until the Host has answered once.
 * `action` is the screen's main action, in the bottom bar above the tabs (DESIGN.md: thumb first).
 */
export function Page({ bar, action, children }: { bar: ComponentChildren; action?: ComponentChildren; children: ComponentChildren }) {
  const info = useStore(hostInfo);
  const withAction = !!(info && action);
  return (
    <>
      {bar}
      <main class={withAction ? 'has-action' : undefined}>
        <UnreachableBanner />
        {info ? children : <SkeletonRows />}
      </main>
      {withAction && <div class="actionbar">{action}</div>}
    </>
  );
}

export function Section({ title, action, children }: { title?: string; action?: ComponentChildren; children: ComponentChildren }) {
  return (
    <section class="section">
      {title && <div class="section-head"><h2>{title}</h2>{action}</div>}
      {children}
    </section>
  );
}

/** A screen or a search with nothing to show: an icon, what is missing, and what to do about it. */
export function Empty({ icon, title, body, children }: { icon: LucideIcon; title: string; body: string; children?: ComponentChildren }) {
  return (
    <Section>
      <div class="card empty">
        <span class="empty-ic"><Icon of={icon} size="bar" /></span>
        <h2>{title}</h2>
        <p>{body}</p>
        {children}
      </div>
    </Section>
  );
}

/** A row that opens another screen: icon, title, an optional value at the right, and a chevron. */
export function NavRow({ icon, title, value, onClick }: { icon: LucideIcon; title: string; value?: string; onClick: () => void }) {
  return (
    <div class="row">
      <button type="button" class="row-main" onClick={onClick}>
        <span class="row-lead"><Icon of={icon} /></span>
        <span class="row-text"><span class="row-title">{title}</span></span>
        {value && <span class="row-value">{value}</span>}
        <Icon of={ChevronRight} class="row-chev" />
      </button>
    </div>
  );
}
