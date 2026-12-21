import { describe, expect, it } from "vitest";

import {
  formatCount,
  formatDay,
  formatDuration,
  formatMoment,
  formatName,
  formatPeriod,
  formatPercent,
  formatScore,
} from "../src/format.ts";

describe("formatting", () => {
  it("shows a dash for a missing figure, never zero", () => {
    for (const format of [formatCount, formatPercent, formatScore, formatDuration]) {
      expect(format(null)).toBe("–");
      expect(format(undefined)).toBe("–");
      expect(format(Number.NaN)).toBe("–");
      expect(format(0)).not.toBe("–");
    }
  });

  it("formats counts, shares and scores the Swiss way", () => {
    expect(formatCount(10130)).toBe("10’130");
    expect(formatCount(1_234_567)).toBe("1’234’567");
    expect(formatPercent(0.8937)).toBe("89.4%");
    expect(formatPercent(1)).toBe("100.0%");
    expect(formatScore(4.0056)).toBe("4.01");
  });

  it.each([
    [0, "0s"],
    [11_400, "11s"],
    [59_600, "1m 00s"],
    [379_000, "6m 19s"],
    [3_599_700, "1h 00m"],
    [3_900_000, "1h 05m"],
  ])("formats %i ms as %s", (ms, text) => {
    expect(formatDuration(ms)).toBe(text);
  });

  it("shows moments in the hotline's time zone and days without one", () => {
    expect(formatMoment("2026-01-05T09:30:00.123456Z")).toContain("10:30");
    expect(formatMoment("nonsense")).toBe("–");
    expect(formatMoment(null)).toBe("–");
    expect(formatDay("2026-01-05")).toContain("Monday");
    expect(formatPeriod("2026-01-05", "2026-01-10")).toBe("5–10 Jan 2026");
    expect(formatPeriod("2026-01-05", "2026-01-05")).toBe("5 Jan 2026");
  });

  it("turns queue ids into names", () => {
    expect(formatName("q-billing")).toBe("Billing");
    expect(formatName("normal-week")).toBe("Normal week");
    expect(formatName("")).toBe("");
  });
});
