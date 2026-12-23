// /routing — Routing hub: skills, Ring-Routing queues, Swiss cantonal
// schedules, capacity matrix and the emergency switch. Edits go into a
// draft; publish (or rollback) makes an immutable version that the live ACD
// picks up at once. The emergency switch publishes immediately.
import { useEffect, useState } from "preact/hooks";

import type { RoutingMethod } from "../api/ops.ts";
import {
  type ChannelCapacityRule,
  type RoutingConfig,
  type RoutingValidation,
  routingApi,
  type VersionRecord,
  type VersionSummary,
  type VirtualQueue,
} from "../api/v4.ts";
import { Chip, ErrorNote, PageHead, useLoad } from "../workspace/ui.tsx";
import "./routing.css";

type Tab = "skills" | "queues" | "schedules" | "capacity" | "emergency";
const TABS: { id: Tab; label: string }[] = [
  { id: "skills", label: "Skills" },
  { id: "queues", label: "Queues" },
  { id: "schedules", label: "Schedules" },
  { id: "capacity", label: "Capacity" },
  { id: "emergency", label: "Emergency" },
];

export const METHOD_LABEL: Record<RoutingMethod, string> = {
  all_skills_matching: "All skills matching (longest idle)",
  best_available: "Best available (highest proficiency)",
  ring_routing: "Ring-Routing (expanding rings)",
  predictive: "Weighted model (simulated)",
  preferred_agent: "Preferred agent, then fallback",
};

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const CANTONS = ["ZH", "BE", "LU", "BS", "SG", "AG", "TI", "VD", "VS", "GE", "FR", "GR", "NE", "JU"];

const num = (e: Event) => Number((e.target as HTMLInputElement).value);
const short = (sha: string) => sha.slice(0, 10);
const when = (iso: string) => new Date(iso).toLocaleString("de-CH", { timeZone: "Europe/Zurich" });

/** Copies the config so edits never touch the loaded server state. */
const clone = (c: RoutingConfig): RoutingConfig => JSON.parse(JSON.stringify(c)) as RoutingConfig;

function NumberField(props: { label: string; value: number; min?: number; max?: number; onChange: (v: number) => void }) {
  return (
    <label class="rt-field">
      {props.label}
      <input
        type="number"
        value={String(props.value)}
        min={props.min ?? 0}
        max={props.max}
        onInput={(e) => props.onChange(num(e))}
      />
    </label>
  );
}

function QueueEditor({ q, onChange }: { q: VirtualQueue; onChange: (q: VirtualQueue) => void }) {
  const set = (patch: Partial<VirtualQueue>) => onChange({ ...q, ...patch });
  return (
    <div class="rt-editor" data-testid="rt-queue-editor">
      <h3>
        {q.name} <span class="rt-mono">{q.id}</span>
      </h3>
      <p>
        Channel {q.channel} · skills {(q.required_skills ?? []).join(", ") || "none"} · languages {(q.languages ?? []).join(", ")}
        {q.overflow_vq ? ` · overflow ${q.overflow_vq}` : ""}
      </p>
      <div class="rt-fields">
        <label class="rt-field">
          Routing method
          <select value={q.method} onChange={(e) => set({ method: (e.target as HTMLSelectElement).value as RoutingMethod })}>
            {(Object.keys(METHOD_LABEL) as RoutingMethod[]).map((m) => (
              <option key={m} value={m}>
                {METHOD_LABEL[m]}
              </option>
            ))}
          </select>
        </label>
        <NumberField label="SL target %" value={q.sl_target_pct} max={100} onChange={(v) => set({ sl_target_pct: v })} />
        <NumberField label="SL target s" value={q.sl_target_sec} onChange={(v) => set({ sl_target_sec: v })} />
        <NumberField label="Wrap-up (ACW) s" value={q.acw_sec} onChange={(v) => set({ acw_sec: v })} />
        <NumberField label="Aging every s" value={q.aging.every_sec} onChange={(v) => set({ aging: { ...q.aging, every_sec: v } })} />
        <NumberField label="Aging step" value={q.aging.step} onChange={(v) => set({ aging: { ...q.aging, step: v } })} />
        <NumberField label="Aging max" value={q.aging.max} onChange={(v) => set({ aging: { ...q.aging, max: v } })} />
      </div>
      {q.method === "ring_routing" && (
        <table class="rt-table">
          <caption>Rings: a contact widens to the next ring after its wait threshold</caption>
          <thead>
            <tr>
              <th scope="col">Ring</th>
              <th scope="col">Label</th>
              <th scope="col">After wait (s)</th>
              <th scope="col">Min proficiency</th>
              <th scope="col">Skills</th>
            </tr>
          </thead>
          <tbody>
            {(q.rings ?? []).map((r, i) => {
              const setRing = (patch: Partial<typeof r>) =>
                set({ rings: (q.rings ?? []).map((x, j) => (j === i ? { ...x, ...patch } : x)) });
              return (
                <tr key={r.ring}>
                  <th scope="row">R{r.ring}</th>
                  <td>{r.label}</td>
                  <td>
                    <input
                      type="number"
                      min="0"
                      aria-label={`Ring ${r.ring} wait threshold`}
                      value={String(r.wait_threshold_sec)}
                      onInput={(e) => setRing({ wait_threshold_sec: num(e) })}
                    />
                  </td>
                  <td>
                    <input
                      type="number"
                      min="0"
                      max="5"
                      aria-label={`Ring ${r.ring} minimum proficiency`}
                      value={String(r.min_proficiency)}
                      onInput={(e) => setRing({ min_proficiency: num(e) })}
                    />
                  </td>
                  <td>
                    {(r.required_skills ?? []).join(", ")}
                    {r.relax_skills?.length ? ` (relaxes ${r.relax_skills.join(", ")})` : ""}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </div>
  );
}

function Schedules({ cfg }: { cfg: RoutingConfig }) {
  const status = useLoad((signal) => routingApi.schedules({ signal }), []);
  const [canton, setCanton] = useState("ZH");
  const [year, setYear] = useState(new Date().getFullYear() + 1);
  const holidays = useLoad((signal) => routingApi.holidays(canton, year, { signal }), [canton, year]);
  return (
    <div class="rt-panel">
      <ul class="rt-cards">
        {cfg.schedule_groups.map((g) => {
          const st = status.data?.groups.find((x) => x.group.id === g.id)?.status;
          return (
            <li key={g.id} class="rt-card">
              <h3>{g.name}</h3>
              <p>
                <span class="rt-mono">{g.id}</span> · {g.timezone} · cantons {(g.cantons ?? []).join(", ") || "CH"}
              </p>
              {st && (
                <p>
                  <Chip tone={st.open ? "good" : "warn"}>{st.open ? "Open now" : "Closed now"}</Chip> {st.reason}
                </p>
              )}
              <p class="rt-small">
                {g.business_hours.map((h) => `${WEEKDAYS[h.weekday]} ${h.start}–${h.end}`).join(" · ")}
              </p>
            </li>
          );
        })}
      </ul>
      <div class="rt-row">
        <label class="rt-field">
          Canton
          <select value={canton} onChange={(e) => setCanton((e.target as HTMLSelectElement).value)}>
            {CANTONS.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
        </label>
        <NumberField label="Year" value={year} min={2000} max={2100} onChange={setYear} />
      </div>
      <ErrorNote error={holidays.error} />
      <table class="rt-table" data-testid="rt-holidays">
        <caption>
          Public holidays {canton} {year}
        </caption>
        <thead>
          <tr>
            <th scope="col">Date</th>
            <th scope="col">Holiday</th>
            <th scope="col">Scope</th>
          </tr>
        </thead>
        <tbody>
          {(holidays.data?.holidays ?? []).map((h) => (
            <tr key={h.date + h.name}>
              <td>{h.date}</td>
              <td>{h.name}</td>
              <td>{h.canton ?? "CH"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function CapacityRow({ name, rule, onChange }: { name: string; rule: ChannelCapacityRule; onChange: (r: ChannelCapacityRule) => void }) {
  return (
    <tr>
      <th scope="row">{name}</th>
      <td>
        <input
          type="number"
          min="1"
          max="20"
          aria-label={`${name} max concurrent`}
          value={String(rule.max_concurrent)}
          onInput={(e) => onChange({ ...rule, max_concurrent: num(e) })}
        />
      </td>
      <td>
        <input
          type="checkbox"
          aria-label={`${name} interruptible`}
          checked={rule.interruptible}
          onChange={() => onChange({ ...rule, interruptible: !rule.interruptible })}
        />
      </td>
      <td>{(rule.interruptible_by ?? []).join(", ") || "—"}</td>
      <td>
        <input
          type="number"
          min="0"
          max="10"
          aria-label={`${name} reserve for urgent`}
          value={String(rule.reserve_for_urgent ?? 0)}
          onInput={(e) => onChange({ ...rule, reserve_for_urgent: num(e) })}
        />
      </td>
    </tr>
  );
}

export function Page() {
  const [round, setRound] = useState(0);
  const loaded = useLoad((signal) => routingApi.config({ signal }), [round]);
  const [draft, setDraft] = useState<RoutingConfig | null>(null);
  const [tab, setTab] = useState<Tab>("queues");
  const [queueId, setQueueId] = useState("");
  const [validation, setValidation] = useState<RoutingValidation | null>(null);
  const [note, setNote] = useState("");
  const [message, setMessage] = useState("");
  const [error, setError] = useState<unknown>(null);
  const [reason, setReason] = useState("");
  const [newSkill, setNewSkill] = useState({ id: "", name: "", category: "technical" });

  useEffect(() => {
    if (loaded.data) {
      setDraft(clone(loaded.data.draft));
      setQueueId((id) => id || loaded.data?.draft.queues[0]?.id || "");
    }
  }, [loaded.data]);

  const active: VersionRecord | undefined = loaded.data?.active;
  const versions: VersionSummary[] = loaded.data?.versions ?? [];
  const activeEmergencies = (active?.config.emergency_groups ?? []).filter((g) => g.active);

  const act = async (fn: () => Promise<string>) => {
    setError(null);
    setMessage("");
    try {
      setMessage(await fn());
      setRound((n) => n + 1);
    } catch (err) {
      setError(err);
    }
  };
  const saveDraft = () =>
    act(async () => {
      if (!draft) return "";
      const res = await routingApi.putDraft(draft);
      setValidation(res.validation);
      return res.validation.valid ? "Draft saved and valid." : "Draft saved with validation errors.";
    });
  const publish = () =>
    act(async () => {
      if (draft) {
        const res = await routingApi.putDraft(draft);
        setValidation(res.validation);
        if (!res.validation.valid) throw new Error("Fix the validation errors before publishing.");
      }
      const rec = await routingApi.publish(note || "published from the routing hub");
      setNote("");
      return `Published v${rec.version} (${short(rec.sha256)}). The live ACD uses it now.`;
    });
  const toggle = (id: string, on: boolean) =>
    act(async () => {
      const rec = await routingApi.emergency(id, on, reason);
      return `Emergency ${id} ${on ? "ON" : "OFF"} (v${rec.version}).`;
    });

  const queue = draft?.queues.find((q) => q.id === queueId);
  const setQueue = (q: VirtualQueue) => draft && setDraft({ ...draft, queues: draft.queues.map((x) => (x.id === q.id ? q : x)) });

  return (
    <div class="rt-shell">
      <PageHead title="Routing hub">Skills, Ring-Routing queues, Swiss schedules and capacity. Changes are drafts until published.</PageHead>

      {activeEmergencies.map((g) => (
        <div key={g.id} class="rt-emergency" role="alert" data-testid="rt-emergency-banner">
          <strong>Emergency active: {g.banner_label || g.name}</strong>
          <span>
            {g.reason || "no reason given"}
            {g.author ? ` · ${g.author}` : ""}
          </span>
          <button type="button" class="button button-small" onClick={() => toggle(g.id, false)}>
            End emergency
          </button>
        </div>
      ))}

      <div class="rt-bar">
        <span>
          Active <strong>v{active?.version ?? "–"}</strong> <span class="rt-mono">{active ? short(active.sha256) : ""}</span>
        </span>
        {validation && <Chip tone={validation.valid ? "good" : "bad"}>{validation.valid ? "Draft valid" : `${validation.errors.length} error(s)`}</Chip>}
        <label class="rt-field rt-inline">
          Note
          <input value={note} maxLength={120} onInput={(e) => setNote((e.target as HTMLInputElement).value)} />
        </label>
        <button type="button" class="button button-small" onClick={saveDraft} disabled={!draft}>
          Save draft
        </button>
        <button type="button" class="button button-primary button-small" onClick={publish} disabled={!draft}>
          Publish
        </button>
        <button type="button" class="button button-small" onClick={() => loaded.data && setDraft(clone(loaded.data.draft))}>
          Discard changes
        </button>
      </div>
      {message && <p role="status">{message}</p>}
      <ErrorNote error={error ?? loaded.error} />
      {validation && !validation.valid && (
        <ul class="rt-errors">
          {validation.errors.map((e, i) => (
            <li key={i}>
              <span class="rt-mono">{e.field}</span>: {e.message}
            </li>
          ))}
        </ul>
      )}

      <div class="rt-tabs" role="tablist" aria-label="Routing configuration">
        {TABS.map((t) => (
          <button
            key={t.id}
            type="button"
            role="tab"
            id={`rt-tab-${t.id}`}
            aria-selected={tab === t.id}
            aria-controls="rt-tabpanel"
            class={tab === t.id ? "rt-tab rt-tab-on" : "rt-tab"}
            onClick={() => setTab(t.id)}
          >
            {t.label}
          </button>
        ))}
      </div>

      {draft && (
        <div id="rt-tabpanel" role="tabpanel" aria-labelledby={`rt-tab-${tab}`} class="rt-panel">
          {tab === "skills" && (
            <>
              <table class="rt-table">
                <caption>{draft.skills.length} skills</caption>
                <thead>
                  <tr>
                    <th scope="col">ID</th>
                    <th scope="col">Name</th>
                    <th scope="col">Category</th>
                    <th scope="col">Used by queues</th>
                  </tr>
                </thead>
                <tbody>
                  {draft.skills.map((s) => (
                    <tr key={s.id}>
                      <th scope="row" class="rt-mono">
                        {s.id}
                      </th>
                      <td>{s.name}</td>
                      <td>{s.category ?? ""}</td>
                      <td>{draft.queues.filter((q) => q.required_skills?.includes(s.id)).length}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              <form
                class="rt-row"
                onSubmit={(e) => {
                  e.preventDefault();
                  if (!newSkill.id || !newSkill.name) return;
                  setDraft({ ...draft, skills: [...draft.skills, { ...newSkill }] });
                  setNewSkill({ id: "", name: "", category: "technical" });
                }}
              >
                <label class="rt-field">
                  New skill ID
                  <input value={newSkill.id} pattern="[a-z0-9_]+" onInput={(e) => setNewSkill({ ...newSkill, id: (e.target as HTMLInputElement).value })} />
                </label>
                <label class="rt-field">
                  Name
                  <input value={newSkill.name} onInput={(e) => setNewSkill({ ...newSkill, name: (e.target as HTMLInputElement).value })} />
                </label>
                <label class="rt-field">
                  Category
                  <select value={newSkill.category} onChange={(e) => setNewSkill({ ...newSkill, category: (e.target as HTMLSelectElement).value })}>
                    {["technical", "commercial", "segment", "channel", "language", "operations"].map((c) => (
                      <option key={c} value={c}>
                        {c}
                      </option>
                    ))}
                  </select>
                </label>
                <button type="submit" class="button button-small">
                  Add to draft
                </button>
              </form>
            </>
          )}

          {tab === "queues" && (
            <div class="rt-split">
              <ul class="rt-list" aria-label="Queues">
                {draft.queues.map((q) => (
                  <li key={q.id}>
                    <button
                      type="button"
                      class={q.id === queueId ? "rt-item rt-item-on" : "rt-item"}
                      aria-pressed={q.id === queueId}
                      onClick={() => setQueueId(q.id)}
                    >
                      <span>{q.name}</span>
                      <span class="rt-small">
                        {q.channel} · {METHOD_LABEL[q.method].split(" (")[0]} · {q.sl_target_pct}/{q.sl_target_sec}s
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
              {queue && <QueueEditor q={queue} onChange={setQueue} />}
            </div>
          )}

          {tab === "schedules" && <Schedules cfg={draft} />}

          {tab === "capacity" && (
            <table class="rt-table">
              <caption>Capacity matrix: concurrent contacts per agent and channel</caption>
              <thead>
                <tr>
                  <th scope="col">Channel</th>
                  <th scope="col">Max concurrent</th>
                  <th scope="col">Interruptible</th>
                  <th scope="col">Interrupted by</th>
                  <th scope="col">Reserve for urgent</th>
                </tr>
              </thead>
              <tbody>
                {(["voice", "chat", "email"] as const).map((ch) => (
                  <CapacityRow
                    key={ch}
                    name={ch}
                    rule={draft.capacity[ch]}
                    onChange={(r) => setDraft({ ...draft, capacity: { ...draft.capacity, [ch]: r } })}
                  />
                ))}
              </tbody>
            </table>
          )}

          {tab === "emergency" && (
            <>
              <label class="rt-field">
                Reason (shown on the banner and journaled)
                <input value={reason} maxLength={200} onInput={(e) => setReason((e.target as HTMLInputElement).value)} />
              </label>
              <ul class="rt-cards">
                {(active?.config.emergency_groups ?? []).map((g) => (
                  <li key={g.id} class={g.active ? "rt-card rt-card-alert" : "rt-card"}>
                    <h3>{g.name}</h3>
                    <p>
                      <span class="rt-mono">{g.id}</span> · scope {g.scope}
                      {g.queue_ids?.length ? ` · ${g.queue_ids.join(", ")}` : ""}
                    </p>
                    <label class="rt-switch">
                      <input
                        type="checkbox"
                        role="switch"
                        aria-checked={g.active}
                        checked={g.active}
                        onChange={() => toggle(g.id, !g.active)}
                        data-testid={`rt-switch-${g.id}`}
                      />
                      {g.active ? "Active" : "Inactive"}
                    </label>
                  </li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}

      <section aria-labelledby="rt-versions-title">
        <h2 id="rt-versions-title">Versions</h2>
        <ol class="rt-versions">
          {versions.map((v) => (
            <li key={v.version}>
              <strong>v{v.version}</strong> <span class="rt-mono">{short(v.sha256)}</span> · {v.author} · {when(v.published_at)}
              {v.note ? ` · ${v.note}` : ""}
              {v.version !== active?.version && (
                <button
                  type="button"
                  class="button button-small"
                  onClick={() =>
                    act(async () => {
                      const rec = await routingApi.rollback(v.version, `rollback to v${v.version}`);
                      return `Rolled back: v${rec.version} now has the content of v${v.version}.`;
                    })
                  }
                >
                  Roll back to v{v.version}
                </button>
              )}
            </li>
          ))}
        </ol>
      </section>
    </div>
  );
}
