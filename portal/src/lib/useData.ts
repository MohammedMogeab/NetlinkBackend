import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError } from './api';

// One loader, so every screen has the same three states.
//
// Not a data-fetching library. This app makes six read requests in total and
// never caches across screens — an operator opens it to check one number, and
// a stale cached figure about money is worse than a second of loading.
//
// What it does carry is the thing hand-rolled loaders forget: an AbortController
// per run, so navigating away mid-request does not later set state on an
// unmounted screen, and a slow first request cannot overwrite a fast second one
// with older data.

export type State<T> =
  | { status: 'loading'; data: null; error: null }
  | { status: 'ready'; data: T; error: null }
  | { status: 'failed'; data: null; error: ApiError | Error };

export function useData<T>(
  load: (signal: AbortSignal) => Promise<T>,
  deps: unknown[] = [],
): State<T> & { reload: () => void } {
  const [state, setState] = useState<State<T>>({ status: 'loading', data: null, error: null });
  const [nonce, setNonce] = useState(0);

  // The loader is referenced through a ref so that an inline arrow function —
  // which every call site writes — does not re-run the effect on every render.
  // deps is what decides when to reload, and it is the caller's to get right.
  const loadRef = useRef(load);
  loadRef.current = load;

  useEffect(() => {
    const controller = new AbortController();
    let live = true;

    setState({ status: 'loading', data: null, error: null });

    loadRef
      .current(controller.signal)
      .then((data) => {
        if (live) setState({ status: 'ready', data, error: null });
      })
      .catch((err: unknown) => {
        // An abort is not a failure. Without this, leaving a page fast enough
        // paints an error on the page you are arriving at.
        if (controller.signal.aborted) return;
        if (!live) return;
        setState({
          status: 'failed',
          data: null,
          error: err instanceof Error ? err : new Error(String(err)),
        });
      });

    return () => {
      live = false;
      controller.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, nonce]);

  const reload = useCallback(() => setNonce((n) => n + 1), []);

  return { ...state, reload };
}
