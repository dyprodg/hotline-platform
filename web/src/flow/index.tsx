// /flow: the live traffic as a particle river. Core traffic comes from the
// wallboard stream (differences between snapshots), CRM traffic from the
// CRM's own event stream. The canvas is decoration with a summary; every
// figure is also on the page as text and in the event table.
import { useEffect, useMemo, useReducer, useRef, useState } from "preact/hooks";

import type { CRMEvent, EdgeID } from "../api/crm.ts";
import { formatCount, formatMoment } from "../format.ts";
import { intervalTotals, type Snapshot } from "../wallboard/snapshot.ts";
import { connect } from "../wallboard/stream.ts";
import { FlowEngine } from "./engine.ts";
import "./flow.css";
import {
  ambientSpawns,
  countsOf,
  type Counts,
  deriveStep,
  describeStep,
  type FlowEventRow,
  NODES,
  type NodeID,
  pushRow,
  spawnFromEvent,
  STAGE_NOTES,
  stageCounts,
  summarize,
} from "./model.ts";

const SUMMARY_EVERY_MS = 60_000;
const CRM_EVENTS_URL = "/api/v1/crm/events";

interface FlowState {
  snapshot: Snapshot | null;
  rows: FlowEventRow[];
  crmEdges: Partial<Record<EdgeID, number>>;
  crmEvents: number;
  live: boolean;
}

type FlowAction =
  | { type: "snapshot"; snapshot: Snapshot; row: FlowEventRow | null }
  | { type: "lost" }
  | { type: "crm"; event: CRMEvent; row: FlowEventRow };

function reducer(state: FlowState, action: FlowAction): FlowState {
  switch (action.type) {
    case "snapshot":
      return {
        ...state,
        snapshot: action.snapshot,
        live: true,
        rows: action.row ? pushRow(state.rows, action.row) : state.rows,
      };
    case "lost":
      return { ...state, live: false };
    case "crm":
      return {
        ...state,
        crmEvents: state.crmEvents + 1,
        crmEdges: { ...state.crmEdges, [action.event.edge]: (state.crmEdges[action.event.edge] ?? 0) + 1 },
        rows: pushRow(state.rows, action.row),
      };
  }
}

const initial: FlowState = { snapshot: null, rows: [], crmEdges: {}, crmEvents: 0, live: false };

const reducedMotion = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;

export function Page() {
  const [state, dispatch] = useReducer(reducer, initial);
  const canvas = useRef<HTMLCanvasElement>(null);
  const engine = useRef<FlowEngine | null>(null);
  const [paused, setPaused] = useState(false);
  const [selected, setSelected] = useState<NodeID>("queue");
  const [summary, setSummary] = useState(() => summarize(null, 0));
  const still = useMemo(reducedMotion, []);
  const latest = useRef(state);
  latest.current = state;

  // The engine, its size and its colours.
  useEffect(() => {
    const el = canvas.current;
    if (!el) return;
    const e = new FlowEngine(el);
    engine.current = e;
    e.readPalette();
    e.resize();
    const observer = new ResizeObserver(() => e.resize());
    observer.observe(el);
    const scheme = matchMedia("(prefers-color-scheme: dark)");
    const recolour = () => {
      e.readPalette();
      e.draw();
    };
    scheme.addEventListener("change", recolour);
    // A theme picked in the topbar (<html data-theme>) recolours as well.
    const theme = new MutationObserver(recolour);
    theme.observe(document.documentElement, { attributeFilter: ["data-theme"] });
    return () => {
      e.stop();
      observer.disconnect();
      theme.disconnect();
      scheme.removeEventListener("change", recolour);
    };
  }, []);

  // Runs only while visible, not paused and motion is welcome; starts after
  // the first paint so it never delays the page.
  useEffect(() => {
    const e = engine.current;
    if (!e || still) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const sync = () => {
      if (paused || document.hidden) e.stop();
      else e.start();
    };
    const begin = () => {
      timer = setTimeout(sync, 0);
    };
    if (document.readyState === "complete") requestAnimationFrame(begin);
    else window.addEventListener("load", begin, { once: true });
    document.addEventListener("visibilitychange", sync);
    return () => {
      clearTimeout(timer);
      window.removeEventListener("load", begin);
      document.removeEventListener("visibilitychange", sync);
      e.stop();
    };
  }, [paused, still]);

  // The wallboard stream: each snapshot step becomes particles.
  useEffect(() => {
    let previous: Counts | null = null;
    let seq = 0;
    return connect((action) => {
      if (action.type === "lost") dispatch({ type: "lost" });
      if (action.type !== "snapshot") return;
      const s = action.snapshot;
      const next = countsOf(s);
      const step = deriveStep(previous, next);
      previous = next;
      const e = engine.current;
      const interval = intervalTotals(s.queues);
      if (e) {
        e.setInterval(interval);
        if (still) e.still(ambientSpawns({ offered: interval.offered * 15, answered: interval.answered * 15, abandoned: interval.abandoned * 15 }, {}, 1));
        else if (step.spawns.length) e.add(step.spawns);
      }
      const what = describeStep(step.delta);
      dispatch({
        type: "snapshot",
        snapshot: s,
        row: what
          ? {
              id: ++seq,
              at: s.asOf ?? "",
              source: "stream",
              what,
              edge: "caller->ivr … queue->agent",
              anomaly: step.delta.abandoned > 0,
            }
          : null,
      });
    });
  }, [still]);

  // The CRM's own events, mapped onto their edges.
  useEffect(() => {
    let source: EventSource | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let failures = 0;
    const open = () => {
      source = new EventSource(CRM_EVENTS_URL);
      source.onopen = () => {
        failures = 0;
      };
      source.onerror = () => {
        source?.close();
        // A server without the CRM: stop asking after a few tries.
        if (++failures < 4) timer = setTimeout(open, 5000 * failures);
      };
      source.addEventListener("crm", (message) => {
        try {
          const event = JSON.parse((message as MessageEvent<string>).data) as CRMEvent;
          if (typeof event.edge !== "string") return;
          if (!still) engine.current?.add([spawnFromEvent(event)], performance.now(), 200);
          dispatch({
            type: "crm",
            event,
            row: {
              id: 1_000_000 + event.seq,
              at: event.ts,
              source: "crm",
              what: `${event.kind} by ${event.actor}${event.case_id ? `, ${event.case_id}` : ""}`,
              edge: event.edge,
              anomaly: event.severity === "anomaly",
            },
          });
        } catch {
          // Skip a broken message.
        }
      });
    };
    open();
    return () => {
      source?.close();
      clearTimeout(timer);
    };
  }, [still]);

  const stages = stageCounts(state.snapshot, state.crmEdges);
  useEffect(() => {
    const e = engine.current;
    if (!e) return;
    e.selected = selected;
    e.setStages(stages);
  });

  // The accessible summary changes at most once a minute, and not live.
  useEffect(() => {
    const update = () => setSummary(summarize(latest.current.snapshot, latest.current.crmEvents));
    const first = setTimeout(update, 1000);
    const timer = setInterval(update, SUMMARY_EVERY_MS);
    return () => {
      clearTimeout(first);
      clearInterval(timer);
    };
  }, []);

  const pick = (event: MouseEvent) => {
    const el = canvas.current;
    const e = engine.current;
    if (!el || !e) return;
    const box = el.getBoundingClientRect();
    const hit = e.hit(event.clientX - box.left, event.clientY - box.top);
    if (hit) setSelected(hit);
  };

  const node = NODES.find((n) => n.id === selected);
  return (
    <>
      <header class="page-head">
        <h1 tabIndex={-1}>Traffic flow</h1>
        <div class="page-meta">
          <p class={`badge badge-${state.live ? "live" : "connecting"}`} data-testid="flow-connection">
            <span class="badge-dot" aria-hidden="true" />
            {state.live ? "Live" : "Connecting"}
          </p>
          <p>
            As of <time>{formatMoment(state.snapshot?.asOf ?? null)}</time>
          </p>
        </div>
        <p class="page-note">
          Every dot is a contact on its way from the caller to resolution. Red marks abandons, faults and escalations.
        </p>
      </header>
      <section class="flow" aria-labelledby="flow-title">
        <h2 id="flow-title" class="visually-hidden">
          Flow diagram
        </h2>
        <div class="flow-tools">
          <ul class="legend" aria-label="Legend">
            <li>
              <span class="key key-flow" aria-hidden="true" />
              Contact
            </li>
            <li>
              <span class="key key-anomaly" aria-hidden="true" />
              Abandon, fault or escalation
            </li>
          </ul>
          {!still && (
            <button type="button" class="button" aria-pressed={paused} onClick={() => setPaused((p) => !p)} data-testid="flow-pause">
              {paused ? "Resume animation" : "Pause animation"}
            </button>
          )}
        </div>
        <div class="flow-stage">
          <canvas ref={canvas} role="img" aria-label={summary} data-testid="flow-canvas" onClick={pick} />
        </div>
        <div class="flow-inspect">
          <div role="group" aria-label="Stages" class="stage-list">
            {NODES.map((n) => (
              <button
                key={n.id}
                type="button"
                class="stage"
                aria-pressed={n.id === selected}
                onClick={() => setSelected(n.id)}
              >
                <span class="stage-label">{n.label}</span>
                <span class="stage-count">{formatCount(stages[n.id])}</span>
              </button>
            ))}
          </div>
          {node && (
            <dl class="inspector" data-testid="flow-inspector">
              <dt>{node.label}</dt>
              <dd>
                <span class="stat-value">{formatCount(stages[node.id])}</span>
                <span class="stat-note">{STAGE_NOTES[node.id]}</span>
              </dd>
            </dl>
          )}
        </div>
        <details>
          <summary>Show recent events as table</summary>
          <div class="table-box" role="region" aria-label="Recent flow events" tabIndex={0}>
            <table data-testid="flow-events">
              <caption class="visually-hidden">The last 20 flow events, newest first</caption>
              <thead>
                <tr>
                  <th scope="col">Time</th>
                  <th scope="col">Source</th>
                  <th scope="col">What</th>
                  <th scope="col">Edge</th>
                  <th scope="col">Kind</th>
                </tr>
              </thead>
              <tbody>
                {state.rows.map((r) => (
                  <tr key={r.id}>
                    <td>{formatMoment(r.at || null)}</td>
                    <td>{r.source === "crm" ? "CRM" : "Wallboard"}</td>
                    <td>{r.what}</td>
                    <td>
                      <code>{r.edge}</code>
                    </td>
                    <td>{r.anomaly ? "Anomaly" : "Normal"}</td>
                  </tr>
                ))}
                {state.rows.length === 0 && (
                  <tr>
                    <td colSpan={5} class="empty">
                      No events yet. They appear as the figures change.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </details>
      </section>
    </>
  );
}
