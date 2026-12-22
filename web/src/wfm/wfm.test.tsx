import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { setPersona } from "../api/crm.ts";
import {
  type IncidentResult,
  type RoutingSimResult,
  type WeekSchedule,
  wfm,
  type WFMSnapshot,
} from "../api/wfm.ts";
import { formatMinutes } from "./gantt.tsx";
import { mitigationFor } from "./incidents.tsx";
import { Page as WFMPage } from "./index.tsx";

function makeSnapshot(overrides: Partial<WFMSnapshot> = {}): WFMSnapshot {
  const summary = {
    offered: 9120,
    intervals: 1040,
    understaffed_intervals: 12,
    optimal_intervals: 910,
    overstaffed_intervals: 118,
    peak_deficit: 2,
    peak_deficit_at: "monday 09:30",
    deficit_agent_hours: 4.5,
    predicted_sl_pct: 86.4,
    predicted_asa_sec: 14,
    occupancy_pct: 79.2,
    agents_scheduled: 56,
    agents_absent: 0,
    paid_hours: 2140,
    on_queue_hours: 1580.5,
    shrinkage_pct: 26.1,
    arg_violations: 0,
    planning_groups: [
      {
        planning_group_id: "PG_TECH_VOICE",
        offered: 3100,
        intervals: 260,
        understaffed_intervals: 5,
        optimal_intervals: 230,
        overstaffed_intervals: 25,
        peak_deficit: 2,
        deficit_agent_hours: 2.5,
        predicted_sl_pct: 84.2,
        predicted_asa_sec: 16,
        occupancy_pct: 81.4,
      },
      {
        planning_group_id: "PG_COMMERCIAL_OMNI",
        offered: 4200,
        intervals: 260,
        understaffed_intervals: 4,
        optimal_intervals: 225,
        overstaffed_intervals: 31,
        peak_deficit: 1,
        deficit_agent_hours: 1.5,
        predicted_sl_pct: 87.1,
        predicted_asa_sec: 13,
        occupancy_pct: 78.6,
      },
    ],
    active_incidents: [] as string[],
  };

  const arg = {
    week_offset: 0,
    compliant: true,
    checked: 392,
    rules: [
      { rule: "min_daily_rest_11h", description: "At least 11 hours of rest between two shifts", checked: 280, violations: 0 },
      { rule: "max_weekly_hours_42h", description: "Paid hours within 42 hours a week and within the work plan", checked: 56, violations: 0 },
      { rule: "mandatory_breaks", description: "Breaks of 15, 30 or 60 minutes for shifts over 5.5, 7 or 9 hours", checked: 280, violations: 0 },
      { rule: "saturday_rotation", description: "Saturday duty at most once per rotation and within the weekly cap", checked: 10, violations: 0 },
    ],
    violations: [],
  };

  const base: WFMSnapshot = {
    week_offset: 0,
    day: "monday",
    days: ["monday", "tuesday", "wednesday", "thursday", "friday", "saturday"],
    skills: [
      { id: "lang:de", name: "German", category: "language", description: "German and Swiss German" },
      { id: "lang:it", name: "Italian", category: "language", description: "Italian" },
      { id: "tech_fiber", name: "Fiber and internet", category: "product", description: "Fiber faults" },
      { id: "tech_tv", name: "TV and streaming", category: "product", description: "TV box faults" },
      { id: "l2_approval", name: "Second-level approval", category: "governance", description: "Four-eyes approvals" },
    ],
    virtual_queues: [
      {
        id: "VQ_FIBER_TECH_DE",
        name: "Fiber and TV support (German)",
        planning_group_id: "PG_TECH_VOICE",
        channels: ["voice"],
        service_level_pct: 80,
        service_level_sec: 20,
        priority: 3,
        aht_sec: 390,
        daily_volume: 530,
        saturday_factor: 0.1,
        required_skills: ["lang:de", "tech_fiber"],
        optional_skills: ["tech_tv"],
        rings: [
          { ring: 1, from_sec: 0, to_sec: 20, min_proficiency: 4, required_skills: ["lang:de", "tech_fiber", "tech_tv"] },
          { ring: 2, from_sec: 20, to_sec: 60, min_proficiency: 2, required_skills: ["lang:de", "tech_fiber"] },
          { ring: 3, from_sec: 60, to_sec: 0, min_proficiency: 1, required_skills: ["lang:de", "tech_fiber"], overflow_vq: "VQ_L2_ESCALATION" },
        ],
      },
      {
        id: "VQ_L2_ESCALATION",
        name: "Second-level escalation",
        planning_group_id: "PG_TECH_VOICE",
        channels: ["voice", "case"],
        service_level_pct: 85,
        service_level_sec: 30,
        priority: 4,
        aht_sec: 540,
        daily_volume: 85,
        saturday_factor: 0,
        required_skills: ["l2_approval"],
        optional_skills: ["tech_fiber"],
        rings: [
          { ring: 1, from_sec: 0, to_sec: 20, min_proficiency: 4, required_skills: ["l2_approval", "tech_fiber"] },
          { ring: 2, from_sec: 20, to_sec: 60, min_proficiency: 2, required_skills: ["l2_approval"] },
          { ring: 3, from_sec: 60, to_sec: 0, min_proficiency: 1, required_skills: ["l2_approval"] },
        ],
      },
    ],
    planning_groups: [
      {
        id: "PG_TECH_VOICE",
        name: "Technical voice",
        virtual_queues: ["VQ_FIBER_TECH_DE", "VQ_L2_ESCALATION"],
        shrinkage_pct: 28,
        service_level_pct: 80,
        service_level_sec: 20,
        max_occupancy_pct: 88,
      },
      {
        id: "PG_COMMERCIAL_OMNI",
        name: "Commercial omnichannel",
        virtual_queues: [],
        shrinkage_pct: 26,
        service_level_pct: 80,
        service_level_sec: 20,
        max_occupancy_pct: 88,
      },
    ],
    work_plans: [
      {
        id: "WP_FULLTIME_ROTATION_3W",
        name: "Full time, three-week rotation",
        description: "Early, mid and late rotation",
        weekly_hours: 42,
        fte_pct: 100,
        rotation: [{ week: 0, label: "early", start: "07:00", end: "16:00", start_min: 420, end_min: 960 }],
        days: ["monday", "tuesday", "wednesday", "thursday", "friday"],
        lunch_min: 45,
        paid_breaks: 2,
        paid_break_min: 15,
        written_block_min: 0,
      },
      {
        id: "WP_EXPERT_DAY",
        name: "Expert day shift",
        description: "Fixed day shift",
        weekly_hours: 42,
        fte_pct: 100,
        rotation: [{ week: 0, label: "day", start: "08:00", end: "17:00", start_min: 480, end_min: 1020 }],
        days: ["monday", "tuesday", "wednesday", "thursday", "friday"],
        lunch_min: 45,
        paid_breaks: 2,
        paid_break_min: 15,
        written_block_min: 0,
      },
    ],
    teams: [
      { id: "zh-tech", name: "Zurich Tech", site: "Zurich", language: "de" },
      { id: "ch-vip-l2", name: "VIP and Second Level", site: "Bern", language: "de" },
    ],
    agents: [
      {
        id: "zh-tech-01",
        name: "Reto Brunner",
        team_id: "zh-tech",
        site: "Zurich",
        planning_group_id: "PG_TECH_VOICE",
        work_plan_id: "WP_FULLTIME_ROTATION_3W",
        rotation_offset: 0,
        saturday_turnus: true,
        skills: { "lang:de": 5, tech_fiber: 5, tech_tv: 4 },
      },
      {
        id: "ch-vip-l2-01",
        name: "Markus Lehner",
        team_id: "ch-vip-l2",
        site: "Bern",
        planning_group_id: "PG_TECH_VOICE",
        work_plan_id: "WP_EXPERT_DAY",
        rotation_offset: 0,
        saturday_turnus: false,
        skills: { "lang:de": 5, tech_fiber: 5, l2_approval: 5 },
      },
    ],
    incidents: [
      {
        id: "fiber_outage_lugano",
        name: "Fiber Outage Ticino/Lugano",
        description: "Cut backbone fiber near Lugano.",
        days: ["tuesday"],
        start_min: 0,
        end_min: 0,
        impacts: [{ target_type: "planning_group", target_id: "PG_TECH_VOICE", volume_pct: 350 }],
        sick_agents: [],
        active: false,
      },
      {
        id: "flu_wave_sick",
        name: "Winter Flu Wave (6 Agents Sick)",
        description: "Six agents across all five teams call in sick.",
        days: [],
        start_min: 0,
        end_min: 0,
        impacts: [],
        sick_agents: ["zh-tech-03", "zh-tech-09", "bs-mobile-04", "ls-romandie-02", "lu-ticino-05", "ch-vip-l2-07"],
        active: false,
      },
    ],
    schedule: {
      week_offset: 0,
      optimized: true,
      days: ["monday"],
      interval_min: 15,
      agents: [
        {
          agent_id: "zh-tech-01",
          name: "Reto Brunner",
          team_id: "zh-tech",
          planning_group_id: "PG_TECH_VOICE",
          work_plan_id: "WP_FULLTIME_ROTATION_3W",
          rotation_week: 0,
          rotation_label: "early",
          paid_hours: 41.25,
          paid_min: 2475,
          contract_min: 2520,
          rest_before_week_min: 2220,
          saturday_allowed: true,
          prior_saturdays: 0,
          shifts: [
            {
              day: "monday",
              kind: "regular",
              start: "07:00",
              end: "16:00",
              start_min: 420,
              end_min: 960,
              paid_min: 495,
              activities: [
                { kind: "on_queue", start: "07:00", end: "09:30", start_min: 420, end_min: 570, paid: true },
                { kind: "break", start: "09:30", end: "09:45", start_min: 570, end_min: 585, paid: true },
                { kind: "on_queue", start: "09:45", end: "12:00", start_min: 585, end_min: 720, paid: true },
                { kind: "lunch", start: "12:00", end: "12:45", start_min: 720, end_min: 765, paid: false },
                { kind: "on_queue", start: "12:45", end: "16:00", start_min: 765, end_min: 960, paid: true },
              ],
            },
          ],
        },
        {
          agent_id: "ch-vip-l2-01",
          name: "Markus Lehner",
          team_id: "ch-vip-l2",
          planning_group_id: "PG_TECH_VOICE",
          work_plan_id: "WP_EXPERT_DAY",
          rotation_week: 0,
          rotation_label: "day",
          paid_hours: 41.25,
          paid_min: 2475,
          contract_min: 2520,
          rest_before_week_min: 2400,
          saturday_allowed: false,
          prior_saturdays: 0,
          shifts: [
            {
              day: "monday",
              kind: "regular",
              start: "08:00",
              end: "17:00",
              start_min: 480,
              end_min: 1020,
              paid_min: 495,
              activities: [
                { kind: "on_queue", start: "08:00", end: "12:00", start_min: 480, end_min: 720, paid: true },
                { kind: "lunch", start: "12:00", end: "12:45", start_min: 720, end_min: 765, paid: false },
                { kind: "on_queue", start: "12:45", end: "17:00", start_min: 765, end_min: 1020, paid: true },
              ],
            },
          ],
        },
      ],
      intervals: [
        {
          planning_group_id: "PG_TECH_VOICE",
          day: "monday",
          index: 0,
          time: "09:00",
          start_min: 540,
          offered: 24.5,
          aht_sec: 390,
          required_net: 12,
          required_gross: 17,
          scheduled_on_queue: 12,
          net_delta: 0,
          predicted_sl_pct: 84.5,
          predicted_asa_sec: 15,
          occupancy_pct: 82.1,
          status: "optimal",
        },
        {
          planning_group_id: "PG_TECH_VOICE",
          day: "monday",
          index: 1,
          time: "09:15",
          start_min: 555,
          offered: 29.0,
          aht_sec: 390,
          required_net: 14,
          required_gross: 20,
          scheduled_on_queue: 11,
          net_delta: -3,
          predicted_sl_pct: 58.2,
          predicted_asa_sec: 48,
          occupancy_pct: 94.0,
          status: "understaffed",
        },
      ],
      forecast: [{ virtual_queue_id: "VQ_FIBER_TECH_DE", day: "monday", offered: 646 }],
      absences: [],
      intraday_blocks: [],
      arg,
      summary,
    },
    heatmap: [
      {
        planning_group_id: "PG_TECH_VOICE",
        day: "monday",
        cells: [
          { time: "09:00", start_min: 540, offered: 24.5, required_net: 12, scheduled: 12, net_delta: 0, status: "optimal" },
          { time: "09:15", start_min: 555, offered: 29.0, required_net: 14, scheduled: 11, net_delta: -3, status: "understaffed" },
        ],
      },
    ],
    arg,
    kpi: summary,
  };

  return { ...base, ...overrides };
}

interface RecordedCall {
  method: string;
  url: string;
  body: unknown;
  headers: Record<string, string>;
}

let calls: RecordedCall[] = [];
let currentSnapshot: WFMSnapshot;

beforeEach(() => {
  calls = [];
  currentSnapshot = makeSnapshot();

  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body, headers: (init?.headers ?? {}) as Record<string, string> });

    if (method === "GET" && url.startsWith("/api/v1/crm/wfm/snapshot")) {
      return new Response(JSON.stringify(currentSnapshot), { status: 200 });
    }
    if (method === "POST" && url === "/api/v1/crm/wfm/schedule/generate") {
      const sched: WeekSchedule = currentSnapshot.schedule;
      return new Response(JSON.stringify(sched), { status: 200 });
    }
    if (method === "PATCH" && /\/api\/v1\/crm\/wfm\/planning-groups\//.test(url)) {
      const pg = { ...currentSnapshot.planning_groups[0]!, ...(body as Record<string, unknown>) };
      currentSnapshot = {
        ...currentSnapshot,
        planning_groups: [pg, ...currentSnapshot.planning_groups.slice(1)],
      };
      return new Response(JSON.stringify(pg), { status: 200 });
    }
    if (method === "PATCH" && /\/api\/v1\/crm\/wfm\/agents\/[^/]+\/skills$/.test(url)) {
      const patchSkills = (body as { skills: Record<string, number> }).skills;
      const updated = { ...currentSnapshot.agents[0]!, skills: { ...currentSnapshot.agents[0]!.skills, ...patchSkills } };
      currentSnapshot = {
        ...currentSnapshot,
        agents: [updated, ...currentSnapshot.agents.slice(1)],
      };
      return new Response(JSON.stringify(updated), { status: 200 });
    }
    if (method === "PATCH" && /\/api\/v1\/crm\/wfm\/queues\//.test(url)) {
      const vq = { ...currentSnapshot.virtual_queues[0]!, ...(body as Record<string, unknown>) };
      currentSnapshot = {
        ...currentSnapshot,
        virtual_queues: [vq, ...currentSnapshot.virtual_queues.slice(1)],
      };
      return new Response(JSON.stringify(vq), { status: 200 });
    }
    if (method === "POST" && (url === "/api/v1/crm/wfm/intraday/absence" || url === "/api/v1/crm/wfm/intraday/block")) {
      return new Response(JSON.stringify(currentSnapshot.schedule), { status: 200 });
    }
    if (method === "POST" && /\/api\/v1\/crm\/wfm\/incidents\//.test(url)) {
      const active = Boolean((body as { active: boolean }).active);
      const inc = { ...currentSnapshot.incidents[0]!, active };
      const after = {
        ...currentSnapshot.kpi,
        predicted_sl_pct: active ? 61.2 : 86.4,
        deficit_agent_hours: active ? 32.5 : 4.5,
        peak_deficit: active ? 11 : 2,
        offered: active ? 10940 : 9120,
        active_incidents: active ? [inc.id] : [],
      };
      const res: IncidentResult = {
        incident: inc,
        active_incidents: after.active_incidents,
        week_offset: 0,
        before: currentSnapshot.kpi,
        after,
      };
      currentSnapshot = {
        ...currentSnapshot,
        incidents: [inc, ...currentSnapshot.incidents.slice(1)],
        kpi: after,
      };
      return new Response(JSON.stringify(res), { status: 200 });
    }
    if (method === "POST" && url === "/api/v1/crm/wfm/simulate-routing") {
      const sim: RoutingSimResult = {
        request: body as RoutingSimResult["request"],
        on_queue_agents: 24,
        busy_agents: 14,
        rings: [
          {
            ring: 1,
            vq_id: "VQ_FIBER_TECH_DE",
            overflow: false,
            from_sec: 0,
            to_sec: 20,
            min_proficiency: 4,
            required_skills: ["lang:de", "tech_fiber", "tech_tv"],
            matched_agents: 3,
            idle_agents: 0,
            matched_agent_ids: ["zh-tech-01"],
            selected: false,
            skipped_reason: "All matching agents (3) are busy for longer than the ring lasts; the next one is free in 45 s.",
            wait_added_sec: 20,
          },
          {
            ring: 2,
            vq_id: "VQ_FIBER_TECH_DE",
            overflow: false,
            from_sec: 20,
            to_sec: 60,
            min_proficiency: 2,
            required_skills: ["lang:de", "tech_fiber"],
            matched_agents: 8,
            idle_agents: 2,
            matched_agent_ids: ["ch-vip-l2-01", "zh-tech-01"],
            selected: true,
            wait_added_sec: 0,
          },
        ],
        routed: true,
        selected_agent: {
          agent_id: "ch-vip-l2-01",
          name: "Markus Lehner",
          team_id: "ch-vip-l2",
          planning_group_id: "PG_TECH_VOICE",
          skills: [
            { skill_id: "lang:de", proficiency: 5 },
            { skill_id: "tech_fiber", proficiency: 5 },
          ],
          score: 10,
          free_in_sec: 0,
        },
        matched_ring: 2,
        estimated_wait_sec: 20,
        reason: "Ring 2 routed the contact to Markus Lehner after 20 s.",
      };
      return new Response(JSON.stringify(sim), { status: 200 });
    }
    if (method === "POST" && url === "/api/v1/crm/wfm/reset") {
      currentSnapshot = makeSnapshot();
      return new Response(JSON.stringify(currentSnapshot), { status: 200 });
    }
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  sessionStorage.clear();
});

describe("WFM helper functions & API client", () => {
  it("formats minutes and generates targeted mitigation advice", () => {
    expect(formatMinutes(420)).toBe("07:00");
    expect(formatMinutes(585)).toBe("09:45");
    expect(formatMinutes(1140)).toBe("19:00");

    const snap = makeSnapshot();
    const outageAdvice = mitigationFor(snap.incidents[0]!);
    expect(outageAdvice.targetDay).toBe("tuesday");
    expect(outageAdvice.targetPG).toBe("PG_TECH_VOICE");

    const fluAdvice = mitigationFor(snap.incidents[1]!);
    expect(fluAdvice.text).toContain("Skills Matrix");
  });

  it("calls all WFM endpoints with persona header and expected payloads", async () => {
    setPersona("sara-sup");
    await wfm.snapshot(2, "friday");
    expect(calls.at(-1)).toMatchObject({
      method: "GET",
      url: "/api/v1/crm/wfm/snapshot?week=2&day=friday",
      headers: expect.objectContaining({ "X-Hotline-Persona": "sara-sup" }),
    });

    await wfm.generateSchedule(1, true);
    expect(calls.at(-1)).toMatchObject({
      method: "POST",
      url: "/api/v1/crm/wfm/schedule/generate",
      body: { week_offset: 1, optimize: true },
    });

    await wfm.reset();
    expect(calls.at(-1)).toMatchObject({
      method: "POST",
      url: "/api/v1/crm/wfm/reset",
      body: {},
    });
  });
});

describe("WFM Control Tower UI (/wfm)", () => {
  it("renders command header, KPI strip, ArG audit drawer, and handles optimize & reset", async () => {
    render(<WFMPage />);
    expect(await screen.findByTestId("wfm-kpis")).toBeTruthy();
    expect(screen.getByTestId("kpi-sl").textContent).toBe("86.4%");
    expect(screen.getByTestId("kpi-asa").textContent).toBe("14s");
    expect(screen.getByTestId("kpi-deficit").textContent).toBe("4.5h");
    expect(screen.getByTestId("wfm-arg-badge").textContent).toContain("0 violations · ArG compliant");

    // Open collapsible ArG audit drawer
    fireEvent.click(screen.getByTestId("wfm-arg-badge"));
    const drawer = await screen.findByTestId("wfm-arg-drawer");
    expect(within(drawer).getByText(/11h Daily Rest/)).toBeTruthy();
    expect(within(drawer).getByText(/1-in-3 Saturday Rotation/)).toBeTruthy();

    // Auto-Optimize button
    fireEvent.click(screen.getByTestId("wfm-optimize-btn"));
    await waitFor(() =>
      expect(screen.getByTestId("wfm-status").textContent).toContain("ArG solver optimized Week 1"),
    );
    expect(calls.some((c) => c.url === "/api/v1/crm/wfm/schedule/generate")).toBe(true);

    // Switch week & day
    fireEvent.change(screen.getByLabelText("Rotation week"), { target: { value: "2" } });
    await waitFor(() => expect(calls.some((c) => c.url.includes("week=2"))).toBe(true));

    // Reset button
    fireEvent.click(screen.getByTestId("wfm-reset-btn"));
    await waitFor(() => expect(calls.some((c) => c.url === "/api/v1/crm/wfm/reset")).toBe(true));
  });

  it("Tab 1 Heatmap: inspects 15-min interval detail and updates planning group parameters", async () => {
    render(<WFMPage />);
    await screen.findByTestId("heatmap-grid");

    // Click understaffed 09:15 cell
    fireEvent.click(screen.getByRole("button", { name: /09:15 Understaffed/ }));
    const detail = screen.getByTestId("heatmap-detail");
    expect(within(detail).getByText("58.2%")).toBeTruthy();
    expect(within(detail).getByText("48s")).toBeTruthy();
    expect(within(detail).getByText("-3")).toBeTruthy();

    // Update shrinkage and save planning group
    const form = screen.getByTestId("pg-params-form");
    fireEvent.input(within(form).getByLabelText("Shrinkage (%)"), { target: { value: "30" } });
    fireEvent.click(within(form).getByRole("button", { name: /Update Technical voice/ }));
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH" && c.url.includes("/planning-groups/PG_TECH_VOICE"))).toBe(true));
    const patchCall = calls.find((c) => c.method === "PATCH" && c.url.includes("/planning-groups/PG_TECH_VOICE"));
    expect(patchCall?.body).toMatchObject({ shrinkage_pct: 30 });
  });

  it("Tab 2 Gantt & ArG: supports keyboard tab nav, filters agents, and submits intraday absence & block", async () => {
    render(<WFMPage />);
    await screen.findByTestId("wfm-kpis");

    // Keyboard ArrowRight from Tab 1 to Tab 2
    const tab1 = screen.getByRole("tab", { name: "Forecast & Heatmap" });
    fireEvent.keyDown(tab1, { key: "ArrowRight" });
    expect(await screen.findByTestId("wfm-gantt-tab")).toBeTruthy();
    expect(screen.getByTestId("arg-audit-gantt")).toBeTruthy();

    // Filter by team
    fireEvent.change(screen.getByLabelText("Team"), { target: { value: "zh-tech" } });
    expect(screen.getByTestId("gantt-row-zh-tech-01")).toBeTruthy();
    expect(screen.queryByTestId("gantt-row-ch-vip-l2-01")).toBeNull();

    // Open inline Intraday Drawer for Reto Brunner
    fireEvent.click(within(screen.getByTestId("gantt-row-zh-tech-01")).getByRole("button"));
    const drawer = await screen.findByTestId("intraday-drawer-zh-tech-01");

    // Submit intraday training block
    fireEvent.click(within(drawer).getByRole("button", { name: "Add block" }));
    await waitFor(() => expect(screen.getByTestId("wfm-status").textContent).toContain("Added training block"));
    expect(calls.some((c) => c.url === "/api/v1/crm/wfm/intraday/block")).toBe(true);

    // Submit absence once drawer finishes refreshing
    const applyBtn = within(drawer).getByRole("button", { name: "Apply absence" }) as HTMLButtonElement;
    await waitFor(() => expect(applyBtn.disabled).toBe(false));
    fireEvent.click(applyBtn);
    await waitFor(() => expect(calls.some((c) => c.url === "/api/v1/crm/wfm/intraday/absence")).toBe(true));
  });

  it("Tab 3 Skills Matrix: cycles proficiency on click and sets directly with numeric keyboard shortcut", async () => {
    render(<WFMPage />);
    await screen.findByTestId("wfm-kpis");

    fireEvent.click(screen.getByRole("tab", { name: "Skills Matrix" }));
    await screen.findByTestId("skills-matrix");
    expect(screen.getByTestId("skill-count-lang:de").textContent).toBe("2/2");

    // Reto Brunner currently has lang:it = 0 -> click sets to 1
    const itCell = screen.getByTestId("skill-zh-tech-01-lang:it");
    fireEvent.click(itCell);
    await waitFor(() => expect(calls.some((c) => c.url === "/api/v1/crm/wfm/agents/zh-tech-01/skills")).toBe(true));
    expect(calls.find((c) => c.url === "/api/v1/crm/wfm/agents/zh-tech-01/skills")?.body).toEqual({
      skills: { "lang:it": 1 },
    });

    // Keyboard shortcut "4" sets directly to 4
    fireEvent.keyDown(itCell, { key: "4" });
    await waitFor(() =>
      expect(
        calls.some(
          (c) =>
            c.url === "/api/v1/crm/wfm/agents/zh-tech-01/skills" &&
            JSON.stringify(c.body) === JSON.stringify({ skills: { "lang:it": 4 } }),
        ),
      ).toBe(true),
    );
  });

  it("Tab 4 Queues & Bullseye: edits VQ inline and runs live routing simulation trace", async () => {
    render(<WFMPage />);
    await screen.findByTestId("wfm-kpis");

    fireEvent.click(screen.getByRole("tab", { name: "Queues & Bullseye" }));
    await screen.findByTestId("wfm-bullseye-tab");

    // Edit VQ_FIBER_TECH_DE
    const vqCard = screen.getByTestId("vq-card-VQ_FIBER_TECH_DE");
    fireEvent.click(within(vqCard).getByRole("button", { name: "Edit VQ_FIBER_TECH_DE" }));
    const vqForm = await screen.findByTestId("vq-form-VQ_FIBER_TECH_DE");
    fireEvent.input(within(vqForm).getByLabelText("Priority (1–10)"), { target: { value: "5" } });
    fireEvent.click(within(vqForm).getByRole("button", { name: "Save queue" }));
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH" && c.url.includes("/queues/VQ_FIBER_TECH_DE"))).toBe(true));

    // Simulate contact routing
    fireEvent.click(screen.getByRole("button", { name: "Simulate Contact Routing" }));
    const result = await screen.findByTestId("routing-sim-result");
    expect(within(result).getByText("Contact Routed")).toBeTruthy();
    expect(within(result).getByText("Markus Lehner")).toBeTruthy();
    expect(within(result).getAllByText(/Ring 2/).length).toBeGreaterThanOrEqual(2);
  });

  it("Tab 5 Live Incidents: toggles incident shock, shows SL/deficit delta, and navigates to heatmap", async () => {
    render(<WFMPage />);
    await screen.findByTestId("wfm-kpis");

    fireEvent.click(screen.getByRole("tab", { name: /Live Incidents/ }));
    await screen.findByTestId("wfm-incidents-tab");

    // Toggle Fiber Outage Lugano ON
    fireEvent.click(screen.getByTestId("incident-toggle-fiber_outage_lugano"));
    const deltaBox = await screen.findByTestId("incident-delta-fiber_outage_lugano");
    expect(within(deltaBox).getByText(/86\.4% → 61\.2%/)).toBeTruthy();
    expect(within(deltaBox).getByText(/4\.5h → 32\.5h/)).toBeTruthy();

    // Quick mitigation button jumps to Heatmap tab on Tuesday / PG_TECH_VOICE
    const card = screen.getByTestId("incident-card-fiber_outage_lugano");
    fireEvent.click(within(card).getByRole("button", { name: "Inspect Heatmap" }));
    expect(await screen.findByTestId("wfm-heatmap-tab")).toBeTruthy();
  });
});
