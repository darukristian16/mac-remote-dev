/** Placeholder rows while a screen's data loads: a list of 64px rows that shimmer (static under reduced motion). */
export function SkeletonRows({ rows = 6 }: { rows?: number }) {
  return (
    <section class="section" aria-busy="true" aria-label="Loading">
      <div class="list">
        {Array.from({ length: rows }, (_, i) => (
          <div class="row skeleton-row" key={i}>
            <span class="sk sk-dot" />
            <span class="skeleton-lines">
              <span class="sk sk-line" style={{ width: `${55 - (i % 3) * 8}%` }} />
              <span class="sk sk-line sk-meta" style={{ width: `${35 - (i % 2) * 6}%` }} />
            </span>
          </div>
        ))}
      </div>
    </section>
  );
}
