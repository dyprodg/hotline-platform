// Golden values computed by internal/kpi/erlang.go (go run against the
// package): the browser must arrive at the same figures as Go.
import { describe, expect, it } from "vitest";

import {
  averageSpeedOfAnswer,
  currentLoad,
  erlangC,
  project,
  requiredAgents,
  serviceLevel,
} from "../src/wallboard/erlang.ts";
import { parseSnapshot } from "../src/wallboard/snapshot.ts";
import { snapshotJson } from "./fixture.ts";

describe("Erlang C, the same as internal/kpi", () => {
  it("matches the Go golden values", () => {
    expect(erlangC(2, 3)).toBeCloseTo(4 / 9, 12);
    expect(erlangC(20, 23)).toBeCloseTo(0.415737574684862, 12);
    expect(erlangC(8.5, 10)).toBeCloseTo(0.529861305115903, 12);
    expect(serviceLevel(20, 23, 300, 20)).toBeCloseTo(0.659622862395449, 12);
    expect(serviceLevel(8.5, 10, 240, 20)).toBeCloseTo(0.532399039435784, 12);
    expect(requiredAgents(240, 300, 0.8, 20)).toBe(25);
    expect(requiredAgents(130, 240, 0.8, 20)).toBe(12);
    expect(requiredAgents(1000, 360, 0.8, 20)).toBe(109);
  });

  it("treats overload and empty input like Go", () => {
    expect(erlangC(5, 5)).toBe(1);
    expect(erlangC(6, 5)).toBe(1);
    expect(erlangC(0, 5)).toBe(1);
    expect(serviceLevel(6, 5, 300, 20)).toBe(0);
    expect(requiredAgents(0, 300, 0.8, 20)).toBe(0);
    expect(averageSpeedOfAnswer(6, 5, 300)).toBe(Infinity);
    expect(averageSpeedOfAnswer(0, 5, 300)).toBe(0);
  });

  it("finds the minimal number of agents", () => {
    const n = requiredAgents(240, 300, 0.8, 20);
    expect(serviceLevel(20, n, 300, 20)).toBeGreaterThanOrEqual(0.8);
    expect(serviceLevel(20, n - 1, 300, 20)).toBeLessThan(0.8);
  });
});

describe("AI deflection", () => {
  const load = { perHour: 240, ahtSec: 300, agents: 23 };

  it("improves service level and speed of answer, and frees agents", () => {
    const now = project(load, 0);
    const ai = project(load, 0.3);
    expect(now.serviceLevel).toBeCloseTo(0.659622862395449, 12);
    expect(now.required).toBe(25);
    expect(ai.serviceLevel).toBeGreaterThan(now.serviceLevel);
    expect(ai.asaSec).toBeLessThan(now.asaSec);
    expect(ai.required).toBe(requiredAgents(168, 300, 0.8, 20));
    expect(ai.required).toBeLessThan(now.required);
  });

  it("clamps the share and handles no load", () => {
    expect(project(load, 2)).toEqual({ serviceLevel: 1, asaSec: 0, required: 0 });
    expect(project(load, -1)).toEqual(project(load, 0));
  });

  it("reads the load of the running quarter hour from a snapshot", () => {
    // 09:30:00.5Z: the interval has just begun, so at least five minutes count.
    const l = currentLoad(parseSnapshot(snapshotJson()));
    expect(l).not.toBeNull();
    expect(l?.perHour).toBeCloseTo((9 * 3600) / 300, 6);
    expect(l?.ahtSec).toBe(379);
    expect(l?.agents).toBe(16);
  });

  it("has no load without contacts", () => {
    const s = parseSnapshot(snapshotJson());
    expect(currentLoad({ ...s, queues: [] })).toBeNull();
    expect(currentLoad({ ...s, asOf: null })).toBeNull();
  });
});
