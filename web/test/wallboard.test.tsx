import { cleanup, render, screen, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { intervalTotals, parseSnapshot } from "../src/wallboard/snapshot.ts";
import { type Action, initialState, reducer, type State } from "../src/wallboard/store.ts";
import { connect, QUIET_MS, retryDelay } from "../src/wallboard/stream.ts";
import { WallboardView } from "../src/wallboard/view.tsx";
import { snapshotJson } from "./fixture.ts";

afterEach(cleanup);

describe("parseSnapshot", () => {
  it("reads 64-bit integers from strings", () => {
    const s = parseSnapshot(snapshotJson());
    expect(s.queues[0]).toMatchObject({ id: "q-billing", longestWaitMs: 95_000, today: { asaMs: 11_000, ahtMs: 379_000 } });
    expect(s.today).toMatchObject({ offered: 1200, firstContactResolution: 0.77, csat: 4.01 });
  });

  it("keeps apart zero and nothing to measure", () => {
    const sales = parseSnapshot(snapshotJson()).queues[1];
    expect(sales?.today).toMatchObject({ offered: 0, serviceLevel: null, abandonRate: null, asaMs: null, ahtMs: null });
    expect(sales?.interval).toMatchObject({ serviceLevel: 1, abandonRate: 0 });
  });

  it("rejects anything else", () => {
    for (const text of ["", "null", "[]", "{}", '{"events":"1"}', "<html>"]) expect(() => parseSnapshot(text)).toThrow();
  });

  it("adds up the interval", () => {
    expect(intervalTotals(parseSnapshot(snapshotJson()).queues)).toEqual({ offered: 9, answered: 7, abandoned: 1 });
  });
});

describe("reducer", () => {
  const snapshot = parseSnapshot(snapshotJson());
  const play = (...actions: Action[]) => actions.reduce(reducer, initialState);

  it("waits when connected without figures, and is live with them", () => {
    expect(play({ type: "connected" }).connection).toBe("waiting");
    expect(play({ type: "connected" }, { type: "snapshot", snapshot })).toMatchObject({ connection: "live", snapshot });
    expect(play({ type: "snapshot", snapshot }, { type: "lost" }, { type: "connected" }).connection).toBe("live");
  });

  it("keeps the figures while the connection is down", () => {
    const state = play({ type: "snapshot", snapshot }, { type: "lost" });
    expect(state).toEqual({ connection: "reconnecting", snapshot, failures: 1 });
    expect([{ type: "lost" } as const, { type: "lost" } as const].reduce(reducer, state)).toMatchObject({
      connection: "offline",
      snapshot,
    });
  });

  it("counts failures from zero again after a sign of life", () => {
    const lost = { type: "lost" } as const;
    expect(play(lost, lost, { type: "connected" }, lost)).toMatchObject({ connection: "reconnecting", failures: 1 });
  });
});

it("backs off from one to thirty seconds", () => {
  expect([1, 2, 3, 4, 5, 6, 50].map((n) => retryDelay(n, 1))).toEqual([1000, 2000, 4000, 8000, 16_000, 30_000, 30_000]);
  expect(retryDelay(1, 0)).toBe(750);
});

class FakeEventSource extends EventTarget {
  static all: FakeEventSource[] = [];
  onerror: (() => void) | null = null;
  closed = false;
  constructor() {
    super();
    FakeEventSource.all.push(this);
  }
  close() {
    this.closed = true;
  }
  send(data: string) {
    this.dispatchEvent(new MessageEvent("snapshot", { data }));
  }
  static get current() {
    return this.all.at(-1)!;
  }
}

describe("connect", () => {
  const actions: Action[] = [];
  const types = () => actions.map((a) => a.type);
  const fetchMock = vi.fn<typeof fetch>();
  let stop = () => {};

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal("EventSource", FakeEventSource);
    vi.stubGlobal("fetch", fetchMock);
    fetchMock.mockImplementation(async () => new Response(snapshotJson()));
    FakeEventSource.all = [];
    actions.length = 0;
  });
  afterEach(() => {
    stop();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
  const start = async () => {
    stop = connect((a) => actions.push(a));
    await vi.advanceTimersByTimeAsync(0);
  };

  it("loads the snapshot, then follows the stream", async () => {
    await start();
    expect(types()).toEqual(["snapshot"]);
    FakeEventSource.current.send(snapshotJson(9));
    expect(actions[1]).toMatchObject({ type: "snapshot", snapshot: { queues: [{ waiting: 9 }, {}] } });
  });

  it("opens the stream only once the service has answered", async () => {
    fetchMock.mockImplementation(() => new Promise(() => {}));
    await start();
    expect(FakeEventSource.all).toHaveLength(0);
  });

  it("does not overwrite the stream with an older response", async () => {
    await start();
    let answer = (_: Response) => {};
    fetchMock.mockImplementation(() => new Promise((resolve) => (answer = resolve)));
    await vi.advanceTimersByTimeAsync(QUIET_MS); // the check of a quiet stream
    FakeEventSource.current.send(snapshotJson(9));
    answer(new Response(snapshotJson(1)));
    await vi.advanceTimersByTimeAsync(0);
    expect(actions.at(-1)).toMatchObject({ snapshot: { queues: [{ waiting: 9 }, {}] } });
  });

  it("reports a service without figures as connected", async () => {
    fetchMock.mockImplementation(async () => new Response("no data yet", { status: 503 }));
    await start();
    expect(types()).toEqual(["connected"]);
  });

  it("sends the browser to the login when the session has ended, without retrying", async () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { pathname: "/report", search: "?day=2", assign });
    fetchMock.mockImplementation(async () => new Response('{"error":"authentication required"}', { status: 401 }));
    await start();
    expect(assign).toHaveBeenCalledWith("/login?next=%2Freport%3Fday%3D2");
    await vi.advanceTimersByTimeAsync(10 * QUIET_MS);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(FakeEventSource.all).toHaveLength(0);
    expect(types()).toEqual([]);
  });

  it("reconnects after an error, with growing pauses and one stream at a time", async () => {
    await start();
    fetchMock.mockRejectedValue(new TypeError("network"));
    FakeEventSource.current.onerror?.();
    expect(types()).toEqual(["snapshot", "lost"]);
    await vi.advanceTimersByTimeAsync(1000);
    expect(types()).toEqual(["snapshot", "lost", "lost"]);
    await vi.advanceTimersByTimeAsync(1000);
    expect(types()).toEqual(["snapshot", "lost", "lost"]); // the second pause is longer
    fetchMock.mockImplementation(async () => new Response(snapshotJson()));
    await vi.advanceTimersByTimeAsync(1000);
    expect(types().at(-1)).toBe("snapshot");
    expect(FakeEventSource.all).toHaveLength(2);
    expect(FakeEventSource.all.filter((s) => !s.closed)).toHaveLength(1);
  });

  it("notices a dead connection that stays silent", async () => {
    await start();
    fetchMock.mockRejectedValue(new TypeError("network"));
    await vi.advanceTimersByTimeAsync(QUIET_MS);
    expect(types()).toEqual(["snapshot", "lost"]);
  });

  it("ignores a broken message", async () => {
    await start();
    FakeEventSource.current.send("{");
    expect(types()).toEqual(["snapshot"]);
  });

  it("reconnects at once when the browser is back online", async () => {
    await start();
    window.dispatchEvent(new Event("offline"));
    expect(types().at(-1)).toBe("lost");
    window.dispatchEvent(new Event("online"));
    await vi.advanceTimersByTimeAsync(0);
    expect(types().at(-1)).toBe("snapshot");
  });

  it("stops for good", async () => {
    await start();
    stop();
    window.dispatchEvent(new Event("online"));
    await vi.advanceTimersByTimeAsync(10 * QUIET_MS);
    expect(FakeEventSource.all).toHaveLength(1);
    expect(FakeEventSource.current.closed).toBe(true);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});

describe("WallboardView", () => {
  const live: State = { connection: "live", snapshot: parseSnapshot(snapshotJson()), failures: 0 };
  const text = (id: string) => screen.getByTestId(id).textContent;

  it("shows the figures", () => {
    render(<WallboardView state={live} />);
    expect(text("connection")).toBe("Live");
    expect(text("connection-note")).toBe("");
    expect(text("waiting")).toBe("3");
    expect(text("longest-wait")).toBe("1m 35s");
    expect(text("service-level")).toBe("85.0%");
    expect(text("interval-offered")).toBe("9");
    expect(text("agents-interacting")).toBe("12");
    const table = within(screen.getByTestId("queues"));
    expect(table.getByRole("row", { name: /Billing/ }).textContent).toContain("6m 19s");
    expect(table.getByRole("row", { name: /Sales/ }).textContent).toContain("–");
  });

  it("points to the war room in a quiet shift, and only then", () => {
    render(<WallboardView state={live} />);
    expect(screen.queryByTestId("quiet-hint")).toBeNull();
    cleanup();
    const quiet = parseSnapshot(snapshotJson());
    quiet.agents = { ...quiet.agents, loggedIn: 0 };
    render(<WallboardView state={{ ...live, snapshot: quiet }} />);
    expect(text("quiet-hint")).toContain("Quiet shift window");
    expect(screen.getByRole("link", { name: "War Room" }).getAttribute("href")).toBe("/warroom");
  });

  it("shows dashes before the first figures", () => {
    render(<WallboardView state={initialState} />);
    expect(text("connection")).toBe("Connecting");
    for (const id of ["waiting", "service-level", "agents-idle", "offered", "as-of"]) expect(text(id)).toBe("–");
  });

  it("keeps the last figures when offline and says so", () => {
    render(<WallboardView state={{ ...live, connection: "offline", failures: 3 }} />);
    expect(text("connection")).toBe("Offline");
    expect(text("connection-note")).toContain("last figures received");
    expect(text("waiting")).toBe("3");
    expect(screen.getByTestId("figures").className).toBe("stale");
  });
});
