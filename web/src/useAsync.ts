import { useCallback, useEffect, useRef, useState } from "react";
import { subscribe, type Topic } from "./live";

export interface AsyncState<T> {
  data?: T;
  error?: unknown;
  loading: boolean;
  reload: () => void;
}

/**
 * Runs fn whenever deps change; ignores results of superseded calls. With live topics, fn
 * also runs when the server says that kind of data changed (ADR 0025). Those quiet reloads
 * keep the current data on screen: no loading state, and a failure keeps the last result.
 */
export function useAsync<T>(fn: (signal: AbortSignal) => Promise<T>, deps: unknown[], live?: Topic[]): AsyncState<T> {
  const [state, setState] = useState<{ data?: T; error?: unknown; loading: boolean }>({ loading: true });
  const [nonce, setNonce] = useState(0);
  const quiet = useRef(false);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  useEffect(() => {
    const ctrl = new AbortController();
    const isQuiet = quiet.current;
    quiet.current = false;
    if (!isQuiet) setState((s) => ({ ...s, loading: true }));
    fnRef
      .current(ctrl.signal)
      .then((data) => !ctrl.signal.aborted && setState({ data, loading: false }))
      .catch((error) => !ctrl.signal.aborted && setState((s) => (isQuiet && s.data !== undefined ? s : { data: s.data, error, loading: false })));
    return () => ctrl.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, nonce]);
  const reload = useCallback(() => setNonce((n) => n + 1), []);
  const topics = live?.join(",") ?? "";
  useEffect(() => {
    if (!topics) return;
    return subscribe(topics.split(",") as Topic[], () => {
      quiet.current = true;
      setNonce((n) => n + 1);
    });
  }, [topics]);
  return { ...state, reload };
}
