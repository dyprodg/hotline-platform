// /finops — AI FinOps & Hard Budget Circuit Breaker Center.
// Executive Swiss CFO + SRE governance dashboard: MTD/Daily CHF caps, live
// circuit breaker configurator, editable pricing & LLM token table,
// interactive cost what-if estimator, sortable call billing ledger, and
// zero-cost ElevenLabs post_call_transcription webhook simulator.
import { useEffect, useMemo, useState } from "preact/hooks";

import {
  arena,
  type CallCostRecord,
  type CostBreakdown,
  type FinOpsSummary,
  formatMicroCHF,
  type LLMPrice,
} from "../api/arena.ts";
import { formatCHF, formatCount, formatDuration, formatMoment } from "../format.ts";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, Icon, PageHead, toneOf, useLoad } from "../workspace/ui.tsx";
import "./finops.css";

type SortKey = "started_at" | "duration" | "total_chf" | "savings" | "eval";

const SOURCE_LABEL: Record<string, { label: string; tone: "good" | "warn" | "neutral" }> = {
  elevenlabs_live: { label: "ElevenLabs Live", tone: "warn" },
  simulated: { label: "Simulated (CHF 0)", tone: "good" },
  demo_seed: { label: "Demo History", tone: "neutral" },
};

const SAMPLE_WEBHOOK_JSON = JSON.stringify(
  {
    type: "post_call_transcription",
    data: {
      agent_id: "ai-voice-l1",
      conversation_id: "",
      metadata: {
        call_duration_secs: 164,
        charging: {
          llm_usage: {
            initiated_generation: {
              model_usage: {
                "gemini-3.5-flash": {
                  input: { tokens: 21500 },
                  output_total: { tokens: 1850 },
                },
              },
            },
          },
        },
      },
      analysis: {
        call_successful: "success",
        transcript_summary: "Custom webhook test: router reboot & Kombi Trio quote completed.",
        evaluation_criteria_results: {
          identity_verified: { result: "success", rationale: "Verified postcode and birth date." },
          resolution_quality: { result: "success", rationale: "Caller confirmed solution cleanly." },
        },
      },
    },
  },
  null,
  2,
);

function meterTone(spent: number, cap: number): "good" | "warn" | "bad" {
  if (cap <= 0) return "bad";
  const ratio = spent / cap;
  if (ratio >= 0.9) return "bad";
  if (ratio >= 0.65) return "warn";
  return "good";
}

function pctOf(spent: number, cap: number): number {
  if (cap <= 0) return 100;
  return Math.max(0, Math.min(100, Math.round((spent / cap) * 100)));
}

export function Page() {
  const [reload, setReload] = useState(0);
  const summaryLoad = useLoad((signal) => arena.finopsSummary({ signal }), [reload]);
  const callsLoad = useLoad((signal) => arena.finopsCalls(100, { signal }), [reload]);

  const [notice, setNotice] = useState<string | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);

  // Budget form fields
  const [dailyCHF, setDailyCHF] = useState("2.00");
  const [monthlyCHF, setMonthlyCHF] = useState("5.00");
  const [maxCalls, setMaxCalls] = useState("10");
  const [voiceEnabled, setVoiceEnabled] = useState(true);
  const [autoFallback, setAutoFallback] = useState(true);

  // Pricing form fields
  const [planName, setPlanName] = useState("ElevenLabs Creator");
  const [voiceUSDMin, setVoiceUSDMin] = useState("0.08");
  const [silencePct, setSilencePct] = useState("95");
  const [fxRate, setFxRate] = useState("0.880");
  const [humanCHFMin, setHumanCHFMin] = useState("1.45");
  const [defaultModel, setDefaultModel] = useState("gemini-3.5-flash");
  const [modelPrices, setModelPrices] = useState<Record<string, { inUSD: string; outUSD: string }>>({});

  // What-If Estimator state
  const [estDuration, setEstDuration] = useState(210);
  const [estSilence, setEstSilence] = useState(35);
  const [estInTokens, setEstInTokens] = useState(24_000);
  const [estOutTokens, setEstOutTokens] = useState(2_200);
  const [estModel, setEstModel] = useState("gemini-3.5-flash");
  const [estimate, setEstimate] = useState<CostBreakdown | null>(null);

  // Ledger sorting, expansion & webhook simulator
  const [sortKey, setSortKey] = useState<SortKey>("started_at");
  const [sortAsc, setSortAsc] = useState(false);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [customWebhook, setCustomWebhook] = useState(SAMPLE_WEBHOOK_JSON);

  const summary: FinOpsSummary | null = summaryLoad.data;
  const calls: CallCostRecord[] = callsLoad.data?.items ?? [];

  // Sync editable form fields whenever summary refreshes.
  useEffect(() => {
    if (!summary) return;
    setDailyCHF((summary.budget.daily_cap_rappen / 100).toFixed(2));
    setMonthlyCHF((summary.budget.monthly_cap_rappen / 100).toFixed(2));
    setMaxCalls(String(summary.budget.max_daily_live_calls));
    setVoiceEnabled(summary.budget.voice_enabled);
    setAutoFallback(summary.budget.auto_fallback_text);

    setPlanName(summary.pricing.plan_name);
    setVoiceUSDMin((summary.pricing.voice_overage_micro_usd_per_min / 1_000_000).toFixed(3));
    setSilencePct(String(summary.pricing.silence_discount_percent));
    setFxRate((summary.pricing.usd_to_chf_milli / 1000).toFixed(3));
    setHumanCHFMin((summary.pricing.human_agent_rappen_per_min / 100).toFixed(2));
    setDefaultModel(summary.pricing.default_model);
    const nextPrices: Record<string, { inUSD: string; outUSD: string }> = {};
    for (const [m, p] of Object.entries(summary.pricing.llm_models)) {
      nextPrices[m] = {
        inUSD: (p.input_micro_usd_per_mtok / 1_000_000).toFixed(2),
        outUSD: (p.output_micro_usd_per_mtok / 1_000_000).toFixed(2),
      };
    }
    setModelPrices(nextPrices);
  }, [summary]);

  // Run live What-If estimate via POST /v1/finops/estimate.
  useEffect(() => {
    const abort = new AbortController();
    const timer = setTimeout(() => {
      arena
        .estimateCost(
          {
            duration_secs: estDuration,
            silence_secs: estSilence,
            model: estModel,
            input_tokens: estInTokens,
            output_tokens: estOutTokens,
          },
          { signal: abort.signal },
        )
        .then(
          (res) => !abort.signal.aborted && setEstimate(res),
          () => {
            // Keep previous estimate on transient abort/error.
          },
        );
    }, 80);
    return () => {
      clearTimeout(timer);
      abort.abort();
    };
  }, [estDuration, estSilence, estInTokens, estOutTokens, estModel, reload]);

  const saveBudget = async (event: Event) => {
    event.preventDefault();
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      const dailyCap = Math.round(Number(dailyCHF) * 100);
      const monthlyCap = Math.round(Number(monthlyCHF) * 100);
      const callsCap = Math.round(Number(maxCalls));
      await arena.patchBudget({
        daily_cap_rappen: Number.isFinite(dailyCap) ? dailyCap : 200,
        monthly_cap_rappen: Number.isFinite(monthlyCap) ? monthlyCap : 500,
        max_daily_live_calls: Number.isFinite(callsCap) ? callsCap : 10,
        voice_enabled: voiceEnabled,
        auto_fallback_text: autoFallback,
      });
      setNotice("Budget circuit breaker updated.");
      setReload((n) => n + 1);
    } catch (e) {
      setActionError(e);
    } finally {
      setBusy(false);
    }
  };

  const savePricing = async (event: Event) => {
    event.preventDefault();
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      const llm_models: Record<string, LLMPrice> = {};
      for (const [name, row] of Object.entries(modelPrices)) {
        const inp = Math.round(Number(row.inUSD) * 1_000_000);
        const out = Math.round(Number(row.outUSD) * 1_000_000);
        if (Number.isFinite(inp) && Number.isFinite(out)) {
          llm_models[name] = { input_micro_usd_per_mtok: inp, output_micro_usd_per_mtok: out };
        }
      }
      await arena.patchPricing({
        plan_name: planName.trim(),
        voice_overage_micro_usd_per_min: Math.round(Number(voiceUSDMin) * 1_000_000),
        silence_discount_percent: Math.round(Number(silencePct)),
        usd_to_chf_milli: Math.round(Number(fxRate) * 1000),
        human_agent_rappen_per_min: Math.round(Number(humanCHFMin) * 100),
        default_model: defaultModel,
        llm_models,
      });
      setNotice("Pricing table updated. What-If estimator and future calls now use the new rates.");
      setReload((n) => n + 1);
    } catch (e) {
      setActionError(e);
    } finally {
      setBusy(false);
    }
  };

  const triggerWebhookSim = async (useCustom: boolean) => {
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      let payload: unknown = {};
      if (useCustom) {
        payload = JSON.parse(customWebhook) as unknown;
      }
      const rec = await arena.simulateWebhook(payload);
      setNotice(`Ingested simulated post_call_transcription webhook as ${rec.id} (CHF 0.00 live spend).`);
      setExpandedId(rec.id);
      setReload((n) => n + 1);
    } catch (e) {
      setActionError(e);
    } finally {
      setBusy(false);
    }
  };

  const toggleSort = (key: SortKey) => {
    if (sortKey === key) setSortAsc((a) => !a);
    else {
      setSortKey(key);
      setSortAsc(false);
    }
  };

  const sortedCalls = useMemo(() => {
    const list = [...calls];
    const dir = sortAsc ? 1 : -1;
    list.sort((a, b) => {
      switch (sortKey) {
        case "duration":
          return (a.cost.duration_secs - b.cost.duration_secs) * dir;
        case "total_chf":
          return (a.cost.total_micro_chf - b.cost.total_micro_chf) * dir;
        case "savings":
          return (a.cost.savings_vs_human_rappen - b.cost.savings_vs_human_rappen) * dir;
        case "eval":
          return (a.evaluation_score - b.evaluation_score) * dir;
        default:
          return a.started_at.localeCompare(b.started_at) * dir;
      }
    });
    return list;
  }, [calls, sortKey, sortAsc]);

  const totalTokens = useMemo(
    () => (summary?.by_model ?? []).reduce((acc, m) => acc + m.input_tokens + m.output_tokens, 0),
    [summary?.by_model],
  );
  const avgHumanPerCallRappen =
    summary && summary.total_calls > 0 ? Math.round(summary.human_baseline_rappen / summary.total_calls) : 0;
  const silenceSavedPct =
    summary && summary.voice_micro_chf + summary.silence_savings_micro_chf > 0
      ? Math.round((summary.silence_savings_micro_chf / (summary.voice_micro_chf + summary.silence_savings_micro_chf)) * 100)
      : 0;
  const availableModels = useMemo(
    () => Object.keys(summary?.pricing.llm_models ?? { "gemini-3.5-flash": true }),
    [summary?.pricing.llm_models],
  );

  return (
    <div class="finops-shell" data-testid="finops-center">
      <PageHead title="AI FinOps & Budget Circuit Breaker">
        <p>
          Swiss enterprise cost governance for HelvetiaTel Voice AI: live CHF daily & monthly spend caps, automatic
          zero-cost text fallback, silence-discount telemetry, AI vs. human ROI (CHF 1.45/min baseline), and post-call
          webhook ingestion.
        </p>
      </PageHead>

      <ErrorNote error={actionError ?? summaryLoad.error ?? callsLoad.error} />
      {notice && (
        <p class="receipt" role="status" data-testid="finops-notice">
          {notice}
        </p>
      )}

      {summaryLoad.loading && !summary ? (
        <p class="empty" role="status">
          Loading FinOps telemetry…
        </p>
      ) : (
        summary && (
          <>
            {/* Hard Budget Circuit Breaker Status Banner */}
            <section
              class={`finops-breaker${summary.gate.allowed ? "" : " finops-breaker-tripped"}`}
              aria-label="Budget circuit breaker status"
              data-testid="circuit-breaker-banner"
            >
              <div>
                <span
                  class={`finops-breaker-badge${summary.gate.allowed ? " finops-breaker-open" : " finops-breaker-closed"}`}
                  data-testid="circuit-breaker-badge"
                >
                  <Icon name="shield" size={16} />
                  {summary.gate.allowed ? "ARMED · OPEN" : "TRIPPED · TEXT FALLBACK"}
                </span>
                <p class="note">{summary.gate.message}</p>
              </div>
              <dl class="facts">
                <div>
                  <dt>Max Live Call Window</dt>
                  <dd>{summary.gate.allowed ? formatDuration(summary.gate.max_call_secs * 1000) : "0s (Blocked)"}</dd>
                </div>
                <div>
                  <dt>Included Plan Minutes Left</dt>
                  <dd>
                    {formatCount(summary.included_minutes_remaining)} / {formatCount(summary.pricing.included_monthly_minutes)}{" "}
                    min
                  </dd>
                </div>
                <div>
                  <dt>Avg Evaluation Score</dt>
                  <dd>{summary.avg_evaluation_score}% ({summary.evaluated_calls} calls)</dd>
                </div>
              </dl>
            </section>

            {/* Executive KPI Hero Grid */}
            <section class="finops-kpis" aria-label="Executive FinOps KPIs" data-testid="finops-kpis">
              <div class="finops-kpi">
                <span class="finops-kpi-label">MTD Live Spend</span>
                <span class="finops-kpi-value">
                  {formatCHF(summary.gate.monthly_spent_rappen)} / {formatCHF(summary.gate.monthly_cap_rappen)}
                </span>
                <span class="finops-kpi-sub">
                  Remaining: {formatCHF(summary.gate.monthly_remaining_rappen)} · {summary.live_minutes_this_month} live min
                </span>
                <svg class="finops-meter" viewBox="0 0 100 6" preserveAspectRatio="none" aria-hidden="true">
                  <rect class="bar-track" width="100" height="6" />
                  <rect
                    class={`finops-meter-fill ${meterTone(summary.gate.monthly_spent_rappen, summary.gate.monthly_cap_rappen)}`}
                    width={pctOf(summary.gate.monthly_spent_rappen, summary.gate.monthly_cap_rappen)}
                    height="6"
                  />
                </svg>
              </div>

              <div class="finops-kpi">
                <span class="finops-kpi-label">Today’s Live Spend</span>
                <span class="finops-kpi-value">
                  {formatCHF(summary.gate.daily_spent_rappen)} / {formatCHF(summary.gate.daily_cap_rappen)}
                </span>
                <span class="finops-kpi-sub">
                  Live calls today: {summary.gate.live_calls_today} / {summary.gate.max_daily_live_calls}
                </span>
                <svg class="finops-meter" viewBox="0 0 100 6" preserveAspectRatio="none" aria-hidden="true">
                  <rect class="bar-track" width="100" height="6" />
                  <rect
                    class={`finops-meter-fill ${meterTone(summary.gate.daily_spent_rappen, summary.gate.daily_cap_rappen)}`}
                    width={pctOf(summary.gate.daily_spent_rappen, summary.gate.daily_cap_rappen)}
                    height="6"
                  />
                </svg>
              </div>

              <div class="finops-kpi">
                <span class="finops-kpi-label">AI vs. Human Cost / Call</span>
                <span class="finops-kpi-value">
                  {formatMicroCHF(summary.avg_cost_per_call_micro_chf, 2)} vs {formatCHF(avgHumanPerCallRappen)}
                </span>
                <span class="finops-kpi-sub">
                  <strong class="finops-savings">~{summary.savings_percent}% Savings</strong> · Total saved{" "}
                  {formatCHF(summary.savings_vs_human_rappen)}
                </span>
              </div>

              <div class="finops-kpi">
                <span class="finops-kpi-label">Deflection & Silence Discount</span>
                <span class="finops-kpi-value">
                  {summary.deflection_rate_percent}% Deflected · {silenceSavedPct}% Silence Saved
                </span>
                <span class="finops-kpi-sub">
                  {formatCount(totalTokens)} tokens processed · Silence saved{" "}
                  {formatMicroCHF(summary.silence_savings_micro_chf)}
                </span>
              </div>
            </section>

            {/* Hard Budget Circuit Breaker & Editable Pricing Configurator */}
            <Section id="governance" title="Hard Budget Circuit Breaker & Pricing Governance">
              <div class="finops-two-col">
                <form class="finops-card" onSubmit={(e) => void saveBudget(e)} data-testid="budget-form">
                  <h3>Circuit Breaker Controls</h3>
                  <div class="form-grid">
                    <div>
                      <label for="cap-daily">Daily Cap (CHF)</label>
                      <input
                        id="cap-daily"
                        inputMode="decimal"
                        value={dailyCHF}
                        onInput={(e) => setDailyCHF((e.currentTarget as HTMLInputElement).value)}
                      />
                    </div>
                    <div>
                      <label for="cap-monthly">Monthly Cap (CHF)</label>
                      <input
                        id="cap-monthly"
                        inputMode="decimal"
                        value={monthlyCHF}
                        onInput={(e) => setMonthlyCHF((e.currentTarget as HTMLInputElement).value)}
                      />
                    </div>
                    <div>
                      <label for="cap-calls">Max Daily Live Calls</label>
                      <input
                        id="cap-calls"
                        type="number"
                        min="0"
                        max="10000"
                        value={maxCalls}
                        onInput={(e) => setMaxCalls((e.currentTarget as HTMLInputElement).value)}
                      />
                    </div>
                  </div>
                  <label class="check">
                    <input
                      type="checkbox"
                      checked={voiceEnabled}
                      onChange={(e) => setVoiceEnabled((e.currentTarget as HTMLInputElement).checked)}
                    />
                    Live ElevenLabs Voice Enabled (uncheck to trip breaker immediately)
                  </label>
                  <label class="check">
                    <input
                      type="checkbox"
                      checked={autoFallback}
                      onChange={(e) => setAutoFallback((e.currentTarget as HTMLInputElement).checked)}
                    />
                    Auto-Fallback to Zero-Cost Text Simulator when cap reached
                  </label>
                  <div class="actions">
                    <button type="submit" class="button button-primary" disabled={busy}>
                      Save Circuit Breaker
                    </button>
                  </div>
                </form>

                {/* Interactive Cost What-If Estimator */}
                <div class="finops-card" data-testid="cost-estimator">
                  <h3>Interactive Cost What-If Estimator</h3>
                  <div class="finops-sliders">
                    <div class="finops-slider-row">
                      <label for="est-model">LLM Model</label>
                      <select
                        id="est-model"
                        value={estModel}
                        onChange={(e) => setEstModel((e.currentTarget as HTMLSelectElement).value)}
                      >
                        {availableModels.map((m) => (
                          <option key={m} value={m}>
                            {m}
                          </option>
                        ))}
                      </select>
                    </div>
                    <div class="finops-slider-row">
                      <div class="finops-slider-head">
                        <label for="est-duration">Call Duration</label>
                        <strong>{formatDuration(estDuration * 1000)}</strong>
                      </div>
                      <input
                        id="est-duration"
                        type="range"
                        min="30"
                        max="900"
                        step="10"
                        value={estDuration}
                        onInput={(e) => setEstDuration(Number((e.currentTarget as HTMLInputElement).value))}
                      />
                    </div>
                    <div class="finops-slider-row">
                      <div class="finops-slider-head">
                        <label for="est-silence">Silence Span (discounted &gt; {summary.pricing.silence_threshold_secs}s)</label>
                        <strong>{estSilence}s</strong>
                      </div>
                      <input
                        id="est-silence"
                        type="range"
                        min="0"
                        max="300"
                        step="5"
                        value={estSilence}
                        onInput={(e) => setEstSilence(Number((e.currentTarget as HTMLInputElement).value))}
                      />
                    </div>
                    <div class="finops-slider-row">
                      <div class="finops-slider-head">
                        <label for="est-in-tok">Input Tokens</label>
                        <strong>{formatCount(estInTokens)}</strong>
                      </div>
                      <input
                        id="est-in-tok"
                        type="range"
                        min="1000"
                        max="100000"
                        step="1000"
                        value={estInTokens}
                        onInput={(e) => setEstInTokens(Number((e.currentTarget as HTMLInputElement).value))}
                      />
                    </div>
                    <div class="finops-slider-row">
                      <div class="finops-slider-head">
                        <label for="est-out-tok">Output Tokens</label>
                        <strong>{formatCount(estOutTokens)}</strong>
                      </div>
                      <input
                        id="est-out-tok"
                        type="range"
                        min="200"
                        max="15000"
                        step="200"
                        value={estOutTokens}
                        onInput={(e) => setEstOutTokens(Number((e.currentTarget as HTMLInputElement).value))}
                      />
                    </div>
                  </div>
                  {estimate && (
                    <dl class="finops-estimate-box" data-testid="estimate-result">
                      <div>
                        <dt>Voice Cost</dt>
                        <dd>{formatMicroCHF(estimate.voice_micro_chf)}</dd>
                      </div>
                      <div>
                        <dt>LLM Cost</dt>
                        <dd>{formatMicroCHF(estimate.llm_micro_chf)}</dd>
                      </div>
                      <div>
                        <dt>Silence Saved</dt>
                        <dd class="finops-savings">{formatMicroCHF(estimate.silence_savings_micro_chf)}</dd>
                      </div>
                      <div>
                        <dt>Total AI Cost</dt>
                        <dd>{formatMicroCHF(estimate.total_micro_chf)}</dd>
                      </div>
                      <div>
                        <dt>Human Baseline</dt>
                        <dd>{formatCHF(estimate.human_baseline_rappen)}</dd>
                      </div>
                      <div>
                        <dt>Net Savings</dt>
                        <dd class="finops-savings">{formatCHF(estimate.savings_vs_human_rappen)}</dd>
                      </div>
                    </dl>
                  )}
                </div>
              </div>
            </Section>

            {/* Editable Pricing Table & Analytics */}
            <Section id="pricing" title="Pricing Table & Model Token Analytics">
              <div class="finops-two-col">
                <form class="finops-card" onSubmit={(e) => void savePricing(e)} data-testid="pricing-form">
                  <h3>Provider & Baseline Rates</h3>
                  <div class="form-grid">
                    <div class="grow">
                      <label for="p-plan">Plan Tier</label>
                      <input
                        id="p-plan"
                        value={planName}
                        onInput={(e) => setPlanName((e.currentTarget as HTMLInputElement).value)}
                      />
                    </div>
                    <div>
                      <label for="p-voice">Voice USD/min</label>
                      <input
                        id="p-voice"
                        inputMode="decimal"
                        value={voiceUSDMin}
                        onInput={(e) => setVoiceUSDMin((e.currentTarget as HTMLInputElement).value)}
                      />
                    </div>
                    <div>
                      <label for="p-silence">Silence Discount %</label>
                      <input
                        id="p-silence"
                        type="number"
                        min="0"
                        max="100"
                        value={silencePct}
                        onInput={(e) => setSilencePct((e.currentTarget as HTMLInputElement).value)}
                      />
                    </div>
                    <div>
                      <label for="p-fx">USD → CHF FX</label>
                      <input
                        id="p-fx"
                        inputMode="decimal"
                        value={fxRate}
                        onInput={(e) => setFxRate((e.currentTarget as HTMLInputElement).value)}
                      />
                    </div>
                    <div>
                      <label for="p-human">Human CHF/min</label>
                      <input
                        id="p-human"
                        inputMode="decimal"
                        value={humanCHFMin}
                        onInput={(e) => setHumanCHFMin((e.currentTarget as HTMLInputElement).value)}
                      />
                    </div>
                    <div>
                      <label for="p-default-model">Default Model</label>
                      <select
                        id="p-default-model"
                        value={defaultModel}
                        onChange={(e) => setDefaultModel((e.currentTarget as HTMLSelectElement).value)}
                      >
                        {Object.keys(modelPrices).map((m) => (
                          <option key={m} value={m}>
                            {m}
                          </option>
                        ))}
                      </select>
                    </div>
                  </div>
                  <TableBox label="LLM pricing per million tokens">
                    <table>
                      <thead>
                        <tr>
                          <th scope="col">LLM Model</th>
                          <th scope="col">Input USD / 1M</th>
                          <th scope="col">Output USD / 1M</th>
                        </tr>
                      </thead>
                      <tbody>
                        {Object.entries(modelPrices).map(([name, row]) => (
                          <tr key={name}>
                            <th scope="row">
                              <code>{name}</code>
                            </th>
                            <td>
                              <input
                                class="finops-model-input"
                                aria-label={`${name} input USD per 1M tokens`}
                                inputMode="decimal"
                                value={row.inUSD}
                                onInput={(e) =>
                                  setModelPrices((prev) => ({
                                    ...prev,
                                    [name]: { ...row, inUSD: (e.currentTarget as HTMLInputElement).value },
                                  }))
                                }
                              />
                            </td>
                            <td>
                              <input
                                class="finops-model-input"
                                aria-label={`${name} output USD per 1M tokens`}
                                inputMode="decimal"
                                value={row.outUSD}
                                onInput={(e) =>
                                  setModelPrices((prev) => ({
                                    ...prev,
                                    [name]: { ...row, outUSD: (e.currentTarget as HTMLInputElement).value },
                                  }))
                                }
                              />
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </TableBox>
                  <div class="actions">
                    <button type="submit" class="button button-primary" disabled={busy}>
                      Save Pricing Table
                    </button>
                  </div>
                </form>

                {/* Model & Source Breakdown */}
                <div class="finops-card">
                  <h3>Usage by LLM Model & Source</h3>
                  <TableBox label="Cost breakdown by LLM model">
                    <table>
                      <thead>
                        <tr>
                          <th scope="col">Model</th>
                          <th scope="col">Calls</th>
                          <th scope="col">Tokens</th>
                          <th scope="col">LLM CHF</th>
                          <th scope="col">Total CHF</th>
                        </tr>
                      </thead>
                      <tbody>
                        {summary.by_model.map((m) => (
                          <tr key={m.model}>
                            <th scope="row">
                              <code>{m.model}</code>
                            </th>
                            <td>{m.calls}</td>
                            <td>{formatCount(m.input_tokens + m.output_tokens)}</td>
                            <td>{formatMicroCHF(m.llm_micro_chf)}</td>
                            <td>
                              <strong>{formatMicroCHF(m.total_micro_chf)}</strong>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </TableBox>
                  <TableBox label="Cost breakdown by source">
                    <table>
                      <thead>
                        <tr>
                          <th scope="col">Source</th>
                          <th scope="col">Calls</th>
                          <th scope="col">Duration</th>
                          <th scope="col">Simulated / Billed CHF</th>
                        </tr>
                      </thead>
                      <tbody>
                        {summary.by_source.map((src) => {
                          const meta = SOURCE_LABEL[src.source] ?? { label: src.source, tone: "neutral" as const };
                          return (
                            <tr key={src.source}>
                              <th scope="row">
                                <Chip tone={meta.tone}>{meta.label}</Chip>
                              </th>
                              <td>{src.calls}</td>
                              <td>{formatDuration(src.duration_secs * 1000)}</td>
                              <td>{formatMicroCHF(src.total_micro_chf)}</td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </TableBox>
                </div>
              </div>
            </Section>

            {/* Sortable Call Cost Ledger & Post-Call Webhook Simulator */}
            <Section
              id="ledger"
              title="Call Billing Ledger & Post-Call Webhook Tester"
              aside={
                <button
                  type="button"
                  class="button button-primary button-small"
                  disabled={busy}
                  onClick={() => void triggerWebhookSim(false)}
                >
                  <Icon name="tool" size={16} /> Simulate ElevenLabs Post-Call Webhook
                </button>
              }
            >
              <TableBox label="Call cost ledger">
                <table data-testid="finops-ledger">
                  <thead>
                    <tr>
                      <th scope="col">
                        <button type="button" class="finops-sort-btn" onClick={() => toggleSort("started_at")}>
                          Call / Conversation
                        </button>
                      </th>
                      <th scope="col">Agent</th>
                      <th scope="col">
                        <button type="button" class="finops-sort-btn" onClick={() => toggleSort("duration")}>
                          Active / Silence
                        </button>
                      </th>
                      <th scope="col">Model & Tokens</th>
                      <th scope="col">Voice CHF</th>
                      <th scope="col">LLM CHF</th>
                      <th scope="col">
                        <button type="button" class="finops-sort-btn" onClick={() => toggleSort("total_chf")}>
                          Total CHF
                        </button>
                      </th>
                      <th scope="col">
                        <button type="button" class="finops-sort-btn" onClick={() => toggleSort("savings")}>
                          Human Savings
                        </button>
                      </th>
                      <th scope="col">
                        <button type="button" class="finops-sort-btn" onClick={() => toggleSort("eval")}>
                          Evaluation
                        </button>
                      </th>
                      <th scope="col">Details</th>
                    </tr>
                  </thead>
                  <tbody>
                    {sortedCalls.map((c) => {
                      const src = SOURCE_LABEL[c.source] ?? { label: c.source, tone: "neutral" as const };
                      const open = expandedId === c.id;
                      const passCount = c.evaluation.filter((e) => e.result === "success").length;
                      const failCount = c.evaluation.filter((e) => e.result === "failure").length;
                      return (
                        <>
                          <tr key={c.id}>
                            <th scope="row">
                              <div>
                                <code>{c.conversation_id}</code> <Chip tone={src.tone}>{src.label}</Chip>
                              </div>
                              <span class="muted">{c.label}</span>
                            </th>
                            <td>
                              <code>{c.agent_id || "–"}</code>
                            </td>
                            <td>
                              {c.cost.active_secs}s / {c.cost.billable_silence_secs}s
                            </td>
                            <td>
                              <code>{c.model}</code>
                              <br />
                              <span class="muted">{formatCount(c.input_tokens + c.output_tokens)} tok</span>
                            </td>
                            <td>{formatMicroCHF(c.cost.voice_micro_chf)}</td>
                            <td>{formatMicroCHF(c.cost.llm_micro_chf)}</td>
                            <td>
                              <strong>{formatMicroCHF(c.cost.total_micro_chf)}</strong>
                            </td>
                            <td class="finops-savings">{formatCHF(c.cost.savings_vs_human_rappen)}</td>
                            <td>
                              {c.evaluation.length > 0 ? (
                                <Chip tone={failCount > 0 ? "warn" : "good"}>
                                  {passCount}/{c.evaluation.length} pass ({c.evaluation_score}%)
                                </Chip>
                              ) : (
                                <span class="muted">–</span>
                              )}
                            </td>
                            <td>
                              <button
                                type="button"
                                class="button button-small"
                                aria-expanded={open}
                                onClick={() => setExpandedId(open ? null : c.id)}
                              >
                                {open ? "Hide" : "Inspect"}
                              </button>
                            </td>
                          </tr>
                          {open && (
                            <tr key={`${c.id}-details`} class="finops-detail-row" data-testid={`ledger-detail-${c.id}`}>
                              <td colSpan={10}>
                                <div class="finops-detail-grid">
                                  <div>
                                    <strong>Call Summary ({c.id})</strong>
                                    <p class="muted">{c.summary || "No transcript summary recorded."}</p>
                                    <p class="muted">
                                      Started: {formatMoment(c.started_at)} · Turns: {c.transcript_turns} · Credits:{" "}
                                      {c.billed_credits || c.cost.elevenlabs_credits} · Counts against live budget:{" "}
                                      <strong>{c.counts_against_budget ? "Yes" : "No"}</strong>
                                    </p>
                                  </div>
                                  <div>
                                    <strong>Evaluation Criteria ({c.evaluation.length})</strong>
                                    {c.evaluation.length === 0 ? (
                                      <p class="muted">No criteria recorded.</p>
                                    ) : (
                                      <ul class="finops-eval-list">
                                        {c.evaluation.map((ev) => (
                                          <li key={ev.criterion}>
                                            <Chip tone={toneOf(ev.result === "success" ? "pass" : ev.result === "failure" ? "fail" : "warn")}>
                                              {ev.result}
                                            </Chip>{" "}
                                            <code>{ev.criterion}</code>: {ev.rationale}
                                          </li>
                                        ))}
                                      </ul>
                                    )}
                                  </div>
                                  {Object.keys(c.data_collected).length > 0 && (
                                    <div>
                                      <strong>Data Collection</strong>
                                      <ul class="finops-eval-list">
                                        {Object.entries(c.data_collected).map(([k, v]) => (
                                          <li key={k}>
                                            <code>{k}</code>: {v}
                                          </li>
                                        ))}
                                      </ul>
                                    </div>
                                  )}
                                </div>
                              </td>
                            </tr>
                          )}
                        </>
                      );
                    })}
                  </tbody>
                </table>
              </TableBox>

              <details class="finops-webhook-box">
                <summary>Test custom ElevenLabs post_call_transcription JSON payload (zero live spend)</summary>
                <label for="webhook-json" class="muted">
                  Custom post_call_transcription JSON
                </label>
                <textarea
                  id="webhook-json"
                  value={customWebhook}
                  onInput={(e) => setCustomWebhook((e.currentTarget as HTMLTextAreaElement).value)}
                />
                <div class="actions">
                  <button
                    type="button"
                    class="button button-small"
                    disabled={busy}
                    onClick={() => void triggerWebhookSim(true)}
                  >
                    Ingest Custom Webhook JSON
                  </button>
                </div>
              </details>
            </Section>
          </>
        )
      )}
    </div>
  );
}
