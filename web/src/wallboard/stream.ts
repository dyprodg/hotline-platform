// Keeps the wallboard connected: loads the current snapshot, follows the
// event stream and reconnects with backoff.
//
// EventSource reconnects by itself only after some failures; after an HTTP
// error it gives up for good. So every error closes it, and this module
// decides when to try again.
import { toLogin } from "../session.ts";
import { parseSnapshot } from "./snapshot.ts";
import type { Action } from "./store.ts";

const SNAPSHOT_URL = "/api/v1/snapshot";
const STREAM_URL = "/api/v1/stream";

const FIRST_RETRY_MS = 1000;
const MAX_RETRY_MS = 30_000;
/** Outside opening hours the stream is silent, and so is a dead connection. */
export const QUIET_MS = 60_000;

/** Doubles from one to thirty seconds; the random part spreads out clients. */
export function retryDelay(failures: number, random = Math.random()): number {
  const ceiling = Math.min(FIRST_RETRY_MS * 2 ** Math.max(failures - 1, 0), MAX_RETRY_MS);
  return ceiling * (0.75 + random * 0.25);
}

/** Connects and reports through dispatch until the returned function is called. */
export function connect(dispatch: (action: Action) => void): () => void {
  let source: EventSource | null = null;
  let request: AbortController | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let failures = 0;
  let streamed = false; // since the last request for the snapshot

  const close = () => {
    source?.close();
    source = null;
    request?.abort();
    request = null;
    clearTimeout(timer);
  };

  const lost = () => {
    close();
    failures++;
    dispatch({ type: "lost" });
    timer = setTimeout(() => void open(), retryDelay(failures));
  };

  const alive = () => {
    failures = 0;
    clearTimeout(timer);
    timer = setTimeout(() => void load(), QUIET_MS);
  };

  /** Resolves true when the service answered. */
  const load = async (): Promise<boolean> => {
    const own = new AbortController();
    request?.abort();
    request = own;
    streamed = false;
    const timeout = setTimeout(() => own.abort(), 10_000);
    try {
      const response = await fetch(SNAPSHOT_URL, { cache: "no-store", signal: own.signal });
      // The session has ended: sign in again rather than retry.
      if (response.status === 401) {
        close();
        toLogin();
        return false;
      }
      // 503: the service is up but has not received any figures yet.
      if (!response.ok && response.status !== 503) throw new Error(`HTTP ${response.status}`);
      const snapshot = response.ok ? parseSnapshot(await response.text()) : null;
      if (request !== own) return false;
      // What the stream delivered meanwhile is newer.
      if (!streamed) dispatch(snapshot ? { type: "snapshot", snapshot } : { type: "connected" });
      alive();
      return true;
    } catch {
      if (request === own) lost();
      return false;
    } finally {
      clearTimeout(timeout);
    }
  };

  // The stream opens once the snapshot is in: the first figures appear
  // sooner, and a service that is down costs one request, not two.
  async function open() {
    close();
    if (!(await load()) || source) return;
    source = new EventSource(STREAM_URL);
    source.onerror = lost;
    source.addEventListener("snapshot", (event) => {
      try {
        const snapshot = parseSnapshot((event as MessageEvent<string>).data);
        streamed = true;
        dispatch({ type: "snapshot", snapshot });
        alive();
      } catch {
        // Skip a broken message; the next one replaces it anyway.
      }
    });
  }

  // The browser is the first to know when the network comes or goes.
  const online = () => {
    failures = 0;
    void open();
  };
  window.addEventListener("online", online);
  window.addEventListener("offline", lost);
  void open();

  return () => {
    close();
    window.removeEventListener("online", online);
    window.removeEventListener("offline", lost);
  };
}
