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
  /** Failed attempts since the last sign of life. */
  failures: number;
}

export type Action = { type: "connected" } | { type: "snapshot"; snapshot: Snapshot } | { type: "lost" };

export const OFFLINE_AFTER = 3;

export const initialState: State = { connection: "connecting", snapshot: null, failures: 0 };

export function reducer(state: State, action: Action): State {
  switch (action.type) {
    case "connected":
      return { ...state, connection: state.snapshot ? "live" : "waiting", failures: 0 };
    case "snapshot":
      return { connection: "live", snapshot: action.snapshot, failures: 0 };
    case "lost": {
      const failures = state.failures + 1;
      return { ...state, failures, connection: failures >= OFFLINE_AFTER ? "offline" : "reconnecting" };
    }
  }
}
