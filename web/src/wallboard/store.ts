// State of the live connection. The last figures stay on screen whatever
// happens to the connection; only the status changes.
import type { Snapshot } from "./snapshot.ts";

export type Connection =
  | "connecting" // first attempt
  | "waiting" // connected, the platform has no figures yet
  | "live"
  | "reconnecting" // lost, trying again
  | "offline"; // several attempts failed

export interface State {
  connection: Connection;
  snapshot: Snapshot | null;
  /** The figures about five minutes earlier, for the trend arrows. */
  prev?: Snapshot;
  /** Failed attempts since the last sign of life. */
  failures: number;
}

export type Action = { type: "connected" } | { type: "snapshot"; snapshot: Snapshot } | { type: "lost" };

export const OFFLINE_AFTER = 3;

/** Trends compare with the figures of about this long ago. */
export const TREND_MS = 5 * 60_000;

/** Milliseconds between two snapshots; unknown counts as old. */
const age = (now: Snapshot, then: Snapshot) => Math.abs(Date.parse(now.asOf ?? "") - Date.parse(then.asOf ?? "")) || Infinity;

export const initialState: State = { connection: "connecting", snapshot: null, failures: 0 };

export function reducer(state: State, action: Action): State {
  switch (action.type) {
    case "connected":
      return { ...state, connection: state.snapshot ? "live" : "waiting", failures: 0 };
    case "snapshot": {
      const { prev, snapshot } = state;
      // The baseline moves on once it is more than five minutes old.
      const base = prev && age(action.snapshot, prev) < TREND_MS ? prev : snapshot;
      return { connection: "live", snapshot: action.snapshot, failures: 0, ...(base && { prev: base }) };
    }
    case "lost": {
      const failures = state.failures + 1;
      return { ...state, failures, connection: failures >= OFFLINE_AFTER ? "offline" : "reconnecting" };
    }
  }
}
