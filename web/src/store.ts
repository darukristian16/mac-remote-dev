import { useEffect, useState } from 'preact/hooks';

/** A minimal observable value, read in components with useStore. */
export class Store<T> {
  #value: T;
  #subs = new Set<(v: T) => void>();
  constructor(v: T) { this.#value = v; }
  get value(): T { return this.#value; }
  set(v: T) {
    if (Object.is(v, this.#value)) return;
    this.#value = v;
    for (const s of this.#subs) s(v);
  }
  update(fn: (v: T) => T) { this.set(fn(this.#value)); }
  subscribe(fn: (v: T) => void): () => void { this.#subs.add(fn); return () => this.#subs.delete(fn); }
}

export function useStore<T>(s: Store<T>): T {
  const [, force] = useState(0);
  const v = s.value;
  useEffect(() => {
    const off = s.subscribe(() => force((n) => n + 1));
    // The value may have changed between this render and subscribing.
    if (!Object.is(s.value, v)) force((n) => n + 1);
    return off;
  }, [s]);
  return v;
}
