// Typed client of the WFM API behind wallboard-api (/api/v1/crm/wfm/* ->
// crm-service /v1/wfm/*). Mirrors internal/wfm/types.go one to one.
import { request, type RequestOptions } from "./crm.ts";

export type SkillCategory = "language" | "product" | "governance";

export interface Skill {
  id: string;
  name: string;
  category: SkillCategory;
  description: string;
}

export interface AgentSkill {
  skill_id: string;
  proficiency: number;
}

export type Channel = "voice" | "chat" | "case" | "written";

export interface BullseyeRing {
  ring: number;
  from_sec: number;
  to_sec: number;
  min_proficiency: number;
  required_skills: string[];
  overflow_vq?: string;
}

export interface VirtualQueue {
  id: string;
  name: string;
  planning_group_id: string;
  channels: Channel[];
  service_level_pct: number;
  service_level_sec: number;
  priority: number;
  aht_sec: number;
  daily_volume: number;
  saturday_factor: number;
  required_skills: string[];
  optional_skills: string[];
  rings: BullseyeRing[];
}

export interface PlanningGroup {
  id: string;
  name: string;
  virtual_queues: string[];
  shrinkage_pct: number;
  service_level_pct: number;
  service_level_sec: number;
  max_occupancy_pct: number;
}

export interface ShiftPattern {
  week: number;
  label: string;
  start: string;
  end: string;
  start_min: number;
  end_min: number;
}

export interface SaturdayRule {
  every_n_weeks: number;
  rotation_week: number;
  start: string;
  end: string;
  start_min: number;
  end_min: number;
  compensation_min: number;
}

export interface WorkPlan {
  id: string;
  name: string;
  description: string;
  weekly_hours: number;
  fte_pct: number;
  rotation: ShiftPattern[];
  days: string[];
  lunch_min: number;
  paid_breaks: number;
  paid_break_min: number;
  written_block_min: number;
  saturday?: SaturdayRule;
}

export interface Team {
  id: string;
  name: string;
  site: string;
  language: string;
}

export interface WFMAgent {
  id: string;
  name: string;
  team_id: string;
  site: string;
  planning_group_id: string;
  work_plan_id: string;
  rotation_offset: number;
  saturday_turnus: boolean;
  skills: Record<string, number>;
}

export interface IncidentImpact {
  target_type: "planning_group" | "virtual_queue";
  target_id: string;
  volume_pct: number;
}

export interface IncidentPreset {
  id: string;
  name: string;
  description: string;
  days: string[];
  start_min: number;
  end_min: number;
  impacts: IncidentImpact[];
  sick_agents: string[];
  active: boolean;
}

export type ActivityKind = "on_queue" | "break" | "lunch" | "written" | "training" | "meeting" | "sick" | "vacation";

export interface Activity {
  kind: ActivityKind;
  start: string;
  end: string;
  start_min: number;
  end_min: number;
  paid: boolean;
  note?: string;
}

export type ShiftKind = "regular" | "half_day" | "saturday";

export interface Shift {
  day: string;
  kind: ShiftKind;
  start: string;
  end: string;
  start_min: number;
  end_min: number;
  paid_min: number;
  absence?: ActivityKind;
  absence_reason?: string;
  activities: Activity[];
}

export interface AgentWeek {
  agent_id: string;
  name: string;
  team_id: string;
  planning_group_id: string;
  work_plan_id: string;
  rotation_week: number;
  rotation_label: string;
  paid_hours: number;
  paid_min: number;
  contract_min: number;
  rest_before_week_min: number;
  saturday_allowed: boolean;
  prior_saturdays: number;
  shifts: Shift[];
}

export type StaffingStatus = "understaffed" | "optimal" | "overstaffed";

export interface IntervalStaffing {
  planning_group_id: string;
  day: string;
  index: number;
  time: string;
  start_min: number;
  offered: number;
  aht_sec: number;
  required_net: number;
  required_gross: number;
  scheduled_on_queue: number;
  net_delta: number;
  predicted_sl_pct: number;
  predicted_asa_sec: number;
  occupancy_pct: number;
  status: StaffingStatus;
}

export interface VQDayForecast {
  virtual_queue_id: string;
  day: string;
  offered: number;
}

export interface Absence {
  agent_id: string;
  day: string;
  kind: ActivityKind;
  reason?: string;
  source: string;
}

export interface IntradayBlock {
  agent_id: string;
  day: string;
  start_min: number;
  end_min: number;
  kind: ActivityKind;
  note?: string;
}

export interface PlanningGroupSummary {
  planning_group_id: string;
  offered: number;
  intervals: number;
  understaffed_intervals: number;
  optimal_intervals: number;
  overstaffed_intervals: number;
  peak_deficit: number;
  deficit_agent_hours: number;
  predicted_sl_pct: number;
  predicted_asa_sec: number;
  occupancy_pct: number;
}

export interface ScheduleSummary {
  offered: number;
  intervals: number;
  understaffed_intervals: number;
  optimal_intervals: number;
  overstaffed_intervals: number;
  peak_deficit: number;
  peak_deficit_at?: string;
  deficit_agent_hours: number;
  predicted_sl_pct: number;
  predicted_asa_sec: number;
  occupancy_pct: number;
  agents_scheduled: number;
  agents_absent: number;
  paid_hours: number;
  on_queue_hours: number;
  shrinkage_pct: number;
  arg_violations: number;
  planning_groups: PlanningGroupSummary[];
  active_incidents: string[];
}

export interface ArGViolation {
  rule: string;
  agent_id: string;
  agent_name: string;
  day?: string;
  detail: string;
}

export interface ArGRuleResult {
  rule: string;
  description: string;
  checked: number;
  violations: number;
}

export interface ArGReport {
  week_offset: number;
  compliant: boolean;
  checked: number;
  rules: ArGRuleResult[];
  violations: ArGViolation[];
}

export interface WeekSchedule {
  week_offset: number;
  optimized: boolean;
  days: string[];
  interval_min: number;
  agents: AgentWeek[];
  intervals: IntervalStaffing[];
  forecast: VQDayForecast[];
  absences: Absence[];
  intraday_blocks: IntradayBlock[];
  arg: ArGReport;
  summary: ScheduleSummary;
}

export interface RoutingSimRequest {
  vq_id: string;
  day: string;
  time: string;
  week_offset: number;
  extra_skills?: string[];
  busy_rate: number;
}

export interface RoutedAgent {
  agent_id: string;
  name: string;
  team_id: string;
  planning_group_id: string;
  skills: AgentSkill[];
  score: number;
  free_in_sec: number;
}

export interface RingEvaluation {
  ring: number;
  vq_id: string;
  overflow: boolean;
  from_sec: number;
  to_sec: number;
  min_proficiency: number;
  required_skills: string[];
  matched_agents: number;
  idle_agents: number;
  matched_agent_ids: string[];
  selected: boolean;
  skipped_reason?: string;
  wait_added_sec: number;
}

export interface RoutingSimResult {
  request: RoutingSimRequest;
  on_queue_agents: number;
  busy_agents: number;
  rings: RingEvaluation[];
  routed: boolean;
  selected_agent: RoutedAgent | null;
  matched_ring: number;
  overflowed_to_vq?: string;
  estimated_wait_sec: number;
  reason: string;
}

export interface VirtualQueuePatch {
  name?: string;
  service_level_pct?: number;
  service_level_sec?: number;
  priority?: number;
  aht_sec?: number;
  daily_volume?: number;
  saturday_factor?: number;
  rings?: BullseyeRing[];
}

export interface PlanningGroupPatch {
  name?: string;
  shrinkage_pct?: number;
  service_level_pct?: number;
  service_level_sec?: number;
  max_occupancy_pct?: number;
}

export interface IncidentResult {
  incident: IncidentPreset;
  active_incidents: string[];
  week_offset: number;
  before: ScheduleSummary;
  after: ScheduleSummary;
}

export interface HeatmapCell {
  time: string;
  start_min: number;
  offered: number;
  required_net: number;
  scheduled: number;
  net_delta: number;
  status: StaffingStatus;
}

export interface HeatmapRow {
  planning_group_id: string;
  day: string;
  cells: HeatmapCell[];
}

export interface WFMSnapshot {
  week_offset: number;
  day: string;
  days: string[];
  skills: Skill[];
  virtual_queues: VirtualQueue[];
  planning_groups: PlanningGroup[];
  work_plans: WorkPlan[];
  teams: Team[];
  agents: WFMAgent[];
  incidents: IncidentPreset[];
  schedule: WeekSchedule;
  heatmap: HeatmapRow[];
  arg: ArGReport;
  kpi: ScheduleSummary;
}

export interface AbsenceRequest {
  agent_id: string;
  day: string;
  kind: "sick" | "vacation" | "training" | "meeting";
  reason: string;
}

export interface IntradayBlockRequest {
  agent_id: string;
  day: string;
  start_min: number;
  end_min: number;
  kind: "meeting" | "training" | "break" | "written" | "on_queue";
  note: string;
}

const enc = (value: string) => encodeURIComponent(value);

export const wfm = {
  snapshot: (week = 0, day = "", o?: RequestOptions) =>
    request<WFMSnapshot>("GET", `/wfm/snapshot?week=${Math.trunc(week)}&day=${enc(day)}`, undefined, o),

  generateSchedule: (week_offset: number, optimize: boolean, o?: RequestOptions) =>
    request<WeekSchedule>("POST", "/wfm/schedule/generate", { week_offset, optimize }, o),

  updateAgentSkills: (agentId: string, skills: Record<string, number>, o?: RequestOptions) =>
    request<WFMAgent>("PATCH", `/wfm/agents/${enc(agentId)}/skills`, { skills }, o),

  updateVirtualQueue: (vqId: string, patch: VirtualQueuePatch, o?: RequestOptions) =>
    request<VirtualQueue>("PATCH", `/wfm/queues/${enc(vqId)}`, patch, o),

  updatePlanningGroup: (pgId: string, patch: PlanningGroupPatch, o?: RequestOptions) =>
    request<PlanningGroup>("PATCH", `/wfm/planning-groups/${enc(pgId)}`, patch, o),

  markAbsence: (body: AbsenceRequest, o?: RequestOptions) =>
    request<WeekSchedule>("POST", "/wfm/intraday/absence", body, o),

  addIntradayBlock: (body: IntradayBlockRequest, o?: RequestOptions) =>
    request<WeekSchedule>("POST", "/wfm/intraday/block", body, o),

  toggleIncident: (incidentId: string, active: boolean, o?: RequestOptions) =>
    request<IncidentResult>("POST", `/wfm/incidents/${enc(incidentId)}`, { active }, o),

  simulateRouting: (req: RoutingSimRequest, o?: RequestOptions) =>
    request<RoutingSimResult>("POST", "/wfm/simulate-routing", req, o),

  reset: (o?: RequestOptions) => request<WFMSnapshot>("POST", "/wfm/reset", {}, o),
};
