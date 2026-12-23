// /flows — Flow Studio: SVG node designer, inspector, versions with
// rollback and diff, and a step-by-step debugger. CSP-safe: geometry only
// through SVG attributes, state only through classes; no style attributes.
import { Fragment } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import {
  type DebugView,
  type FlowDetail,
  type FlowDiff,
  type FlowDocument,
  type FlowMeta,
  type FlowNode,
  type FlowSummary,
  type FlowValidation,
  flowsApi,
} from "../api/v4.ts";
import { Chip, ErrorNote, PageHead } from "../workspace/ui.tsx";
import {
  allEdges,
  canvasSize,
  deleteNode,
  edgeMid,
  edgePath,
  freeSpot,
  NODE_H,
  NODE_W,
  nextNodeId,
} from "./graph.ts";
import "./flows.css";

const LANGS = ["de", "fr", "it", "rm", "en"] as const;
const short = (sha?: string) => (sha ? sha.slice(0, 10) : "—");

export function Page() {
  const [flows, setFlows] = useState<FlowSummary[]>([]);
  const [meta, setMeta] = useState<FlowMeta | null>(null);
  const [flowId, setFlowId] = useState<string>("");
  const [detail, setDetail] = useState<FlowDetail | null>(null);
  const [doc, setDoc] = useState<FlowDocument | null>(null);
  const [selected, setSelected] = useState<string>("");
  const [validation, setValidation] = useState<FlowValidation | null>(null);
  const [diff, setDiff] = useState<FlowDiff | null>(null);
  const [notice, setNotice] = useState<string>("");
  const [error, setError] = useState<unknown>(null);
  const [debug, setDebug] = useState<DebugView | null>(null);
  const [busy, setBusy] = useState(false);

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const loadFlow = (id: string) =>
    run(async () => {
      const d = await flowsApi.get(id);
      setDetail(d);
      setDoc(structuredClone(d.draft ?? d.published ?? null));
      setSelected("");
      setDiff(null);
      setDebug(null);
      setValidation(null);
    });

  useEffect(() => {
    void run(async () => {
      const [list, m] = await Promise.all([flowsApi.list(), flowsApi.meta()]);
      setFlows(list);
      setMeta(m);
      const first = list[0]?.id;
      if (first) {
        setFlowId(first);
        const d = await flowsApi.get(first);
        setDetail(d);
        setDoc(structuredClone(d.draft ?? d.published ?? null));
      }
    });
  }, []);

  const updateNode = (id: string, patch: Partial<FlowNode>) =>
    setDoc((d) => (d ? { ...d, nodes: d.nodes.map((n) => (n.id === id ? { ...n, ...patch } : n)) } : d));

  const save = () =>
    run(async () => {
      if (!doc) return;
      const r = await flowsApi.save(doc);
      setDoc(structuredClone(r.draft));
      setValidation(r.validation);
      setNotice(r.validation.valid ? "Draft saved and valid." : "Draft saved with issues.");
    });

  const publish = () =>
    run(async () => {
      if (!doc) return;
      await flowsApi.save(doc);
      const p = await flowsApi.publish(doc.id);
      setNotice(`Published v${p.version} · sha256 ${short(p.sha256)}`);
      setFlows(await flowsApi.list());
      setDetail(await flowsApi.get(doc.id));
    });

  const rollback = (v: number) =>
    run(async () => {
      if (!doc) return;
      const p = await flowsApi.rollback(doc.id, v);
      setNotice(`Rolled back: v${p.version} is active`);
      setFlows(await flowsApi.list());
      setDetail(await flowsApi.get(doc.id));
    });

  const showDiff = () =>
    run(async () => {
      if (!doc) return;
      await flowsApi.save(doc);
      setDiff((await flowsApi.diff(doc.id, "active", "draft")).diff);
    });

  const issuesByNode = useMemo(() => {
    const m = new Map<string, string[]>();
    for (const i of validation?.issues ?? []) {
      if (!i.node_id) continue;
      m.set(i.node_id, [...(m.get(i.node_id) ?? []), i.message]);
    }
    return m;
  }, [validation]);

  const visited = useMemo(() => new Set((debug?.trace ?? []).map((s) => s.node)), [debug]);
  const activeVersion = detail?.published?.version ?? 0;
  const node = doc?.nodes.find((n) => n.id === selected) ?? null;

  return (
    <div class="fls">
      <PageHead title="Flow Studio">
        Design, validate and publish routing flows. The debugger runs Data Actions against mock.hotline.internal only.
      </PageHead>
      <ErrorNote error={error} />
      {notice && (
        <p class="fls-notice" role="status">
          {notice}
        </p>
      )}
      <div class="fls-grid">
        <aside class="fls-side" aria-label="Flows and versions">
          <h2>Flows</h2>
          <ul class="fls-list">
            {flows.map((f) => (
              <li key={f.id}>
                <button
                  type="button"
                  class={f.id === flowId ? "fls-item fls-item-on" : "fls-item"}
                  onClick={() => {
                    setFlowId(f.id);
                    void loadFlow(f.id);
                  }}
                >
                  {f.id}
                  <span class="fls-dim">
                    active v{f.active_version} · latest v{f.latest_version}
                  </span>
                </button>
              </li>
            ))}
          </ul>
          <h2>Versions</h2>
          <ul class="fls-list" data-testid="fls-versions">
            {(detail?.versions ?? [])
              .slice()
              .reverse()
              .map((v) => (
                <li key={v.version} class="fls-version">
                  <span>
                    v{v.version} <code>{short(v.sha256)}</code>
                  </span>
                  {v.version === activeVersion ? (
                    <Chip tone="good">active</Chip>
                  ) : (
                    <button type="button" class="button button-small" disabled={busy} onClick={() => void rollback(v.version)}>
                      Roll back
                    </button>
                  )}
                </li>
              ))}
          </ul>
        </aside>

        <section class="fls-main" aria-label="Flow canvas">
          <div class="fls-toolbar">
            <button type="button" class="button button-small" disabled={busy || !doc} onClick={() => void save()}>
              Save draft
            </button>
            <button type="button" class="button button-small" disabled={busy || !doc} onClick={() => void showDiff()}>
              Diff active ↔ draft
            </button>
            <button type="button" class="button button-primary button-small" disabled={busy || !doc} onClick={() => void publish()}>
              Publish
            </button>
            {validation && (
              <Chip tone={validation.valid ? "good" : "bad"}>
                {validation.valid ? "valid" : `${validation.issues?.length ?? 0} issue(s)`}
              </Chip>
            )}
          </div>
          {doc && (
            <Canvas
              doc={doc}
              selected={selected}
              current={debug?.current_node ?? ""}
              visited={visited}
              issues={issuesByNode}
              onSelect={setSelected}
              onMove={(id, x, y) => updateNode(id, { x, y })}
            />
          )}
          {validation && !validation.valid && (
            <ul class="fls-issues" aria-label="Validation issues">
              {(validation.issues ?? []).map((i, k) => (
                <li key={k}>
                  <code>{i.code}</code> {i.node_id && <strong>{i.node_id}</strong>} {i.message}
                </li>
              ))}
            </ul>
          )}
          {doc && (
            <NodeList
              nodes={doc.nodes}
              selected={selected}
              onSelect={setSelected}
              onMove={(id, dx, dy) => {
                const n = doc.nodes.find((x) => x.id === id);
                if (n) updateNode(id, { x: Math.max(0, (n.x ?? 0) + dx), y: Math.max(0, (n.y ?? 0) + dy) });
              }}
            />
          )}
          {diff && <DiffPanel diff={diff} />}
        </section>

        <aside class="fls-side" aria-label="Inspector and debugger">
          {doc && (
            <Inspector
              doc={doc}
              node={node}
              types={meta?.node_types ?? []}
              onPatch={updateNode}
              onAdd={(type) => {
                const id = nextNodeId(doc.nodes);
                setDoc({ ...doc, nodes: [...doc.nodes, { id, type, ...freeSpot(doc.nodes) }] });
                setSelected(id);
              }}
              onDelete={(id) => {
                setDoc({ ...doc, nodes: deleteNode(doc.nodes, id) });
                setSelected("");
              }}
            />
          )}
          {doc && <Debugger flowId={doc.id} view={debug} onView={setDebug} onError={setError} />}
        </aside>
      </div>
    </div>
  );
}

function Canvas(props: {
  doc: FlowDocument;
  selected: string;
  current: string;
  visited: Set<string>;
  issues: Map<string, string[]>;
  onSelect: (id: string) => void;
  onMove: (id: string, x: number, y: number) => void;
}) {
  const { doc } = props;
  const svg = useRef<SVGSVGElement>(null);
  const drag = useRef<{ id: string; cx: number; cy: number; x: number; y: number } | null>(null);
  const byId = new Map(doc.nodes.map((n) => [n.id, n]));
  const edges = allEdges(doc.nodes);
  const { w, h } = canvasSize(doc.nodes);
  const scale = () => {
    const cw = svg.current?.clientWidth ?? 0;
    return cw > 0 ? w / cw : 1;
  };
  return (
    <svg
      ref={svg}
      class="fls-canvas"
      viewBox={`0 0 ${w} ${h}`}
      role="img"
      aria-label={`Flow ${doc.id} with ${doc.nodes.length} nodes`}
      onPointerMove={(e) => {
        const d = drag.current;
        if (!d) return;
        const s = scale();
        props.onMove(d.id, Math.max(0, Math.round(d.x + (e.clientX - d.cx) * s)), Math.max(0, Math.round(d.y + (e.clientY - d.cy) * s)));
      }}
      onPointerUp={() => (drag.current = null)}
      onPointerLeave={() => (drag.current = null)}
    >
      <defs>
        <marker id="fls-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">
          <path d="M0,0 L10,5 L0,10 z" class="fls-arrowhead" />
        </marker>
      </defs>
      {edges.map((e, i) => {
        const a = byId.get(e.from);
        const b = byId.get(e.to);
        if (!a || !b) return null;
        const m = edgeMid(a, b);
        const hot = props.visited.has(e.from) && props.visited.has(e.to);
        return (
          <g key={`${e.from}-${e.label}-${i}`} class={hot ? "fls-edge fls-edge-hot" : "fls-edge"}>
            <path d={edgePath(a, b)} marker-end="url(#fls-arrow)" />
            <text x={m.x} y={m.y} text-anchor="middle">
              {e.label}
            </text>
          </g>
        );
      })}
      {doc.nodes.map((n) => {
        const cls = ["fls-node"];
        if (n.id === props.selected) cls.push("fls-node-sel");
        if (n.id === props.current) cls.push("fls-node-cur");
        else if (props.visited.has(n.id)) cls.push("fls-node-vis");
        if (props.issues.has(n.id)) cls.push("fls-node-bad");
        if (n.id === doc.start) cls.push("fls-node-start");
        return (
          <g
            key={n.id}
            class={cls.join(" ")}
            transform={`translate(${n.x ?? 0},${n.y ?? 0})`}
            data-testid={`fls-node-${n.id}`}
            onPointerDown={(e) => {
              props.onSelect(n.id);
              drag.current = { id: n.id, cx: e.clientX, cy: e.clientY, x: n.x ?? 0, y: n.y ?? 0 };
            }}
            onClick={() => props.onSelect(n.id)}
          >
            <rect width={NODE_W} height={NODE_H} rx="6" />
            <text x="10" y="20" class="fls-node-id">
              {n.id}
            </text>
            <text x="10" y="37" class="fls-node-type">
              {n.type}
            </text>
          </g>
        );
      })}
    </svg>
  );
}

function NodeList(props: {
  nodes: FlowNode[];
  selected: string;
  onSelect: (id: string) => void;
  onMove: (id: string, dx: number, dy: number) => void;
}) {
  const keys: Record<string, [number, number]> = {
    ArrowLeft: [-20, 0],
    ArrowRight: [20, 0],
    ArrowUp: [0, -20],
    ArrowDown: [0, 20],
  };
  return (
    <details class="fls-nodelist">
      <summary>Node list (keyboard: select a node, then arrow keys move it)</summary>
      <ul>
        {props.nodes.map((n) => (
          <li
            key={n.id}
            class={n.id === props.selected ? "fls-li fls-li-sel" : "fls-li"}
            tabIndex={n.id === props.selected ? 0 : -1}
            onKeyDown={(e) => {
              const d = keys[e.key];
              if (d && n.id === props.selected) {
                e.preventDefault();
                props.onMove(n.id, d[0], d[1]);
              }
            }}
          >
            <button type="button" class="button button-small" aria-pressed={n.id === props.selected} onClick={() => props.onSelect(n.id)}>
              {n.id}
            </button>{" "}
            {n.type} at {n.x ?? 0},{n.y ?? 0}
          </li>
        ))}
      </ul>
    </details>
  );
}

function Inspector(props: {
  doc: FlowDocument;
  node: FlowNode | null;
  types: string[];
  onPatch: (id: string, patch: Partial<FlowNode>) => void;
  onAdd: (type: string) => void;
  onDelete: (id: string) => void;
}) {
  const { node, doc } = props;
  const [type, setType] = useState("play_prompt");
  const [json, setJson] = useState("");
  const [jsonErr, setJsonErr] = useState("");
  useEffect(() => {
    setJson(JSON.stringify(node?.config ?? {}, null, 2));
    setJsonErr("");
  }, [node?.id]);
  const ids = doc.nodes.map((n) => n.id).filter((id) => id !== node?.id);
  const target = (value: string | undefined, onChange: (v: string) => void, label: string) => (
    <label class="fls-field">
      {label}
      <select value={value ?? ""} onChange={(e) => onChange((e.target as HTMLSelectElement).value)}>
        <option value="">—</option>
        {ids.map((id) => (
          <option key={id} value={id}>
            {id}
          </option>
        ))}
      </select>
    </label>
  );
  return (
    <section class="fls-panel" aria-label="Inspector" data-testid="fls-inspector">
      <h2>Inspector</h2>
      <div class="fls-add">
        <label class="fls-field">
          New node
          <select value={type} onChange={(e) => setType((e.target as HTMLSelectElement).value)}>
            {props.types.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </select>
        </label>
        <button type="button" class="button button-small" onClick={() => props.onAdd(type)}>
          Add node
        </button>
      </div>
      {!node ? (
        <p class="fls-dim">Select a node on the canvas or in the node list.</p>
      ) : (
        <div class="fls-form">
          <p>
            <strong>{node.id}</strong> · <code>{node.type}</code>
          </p>
          {target(node.next, (v) => props.onPatch(node.id, v ? { next: v } : { next: "" }), "next")}
          {Object.keys(node.on ?? {}).map((k) =>
            target(node.on?.[k], (v) => props.onPatch(node.id, { on: { ...node.on, [k]: v } }), `on.${k}`),
          )}
          <label class="fls-field">
            Config (JSON)
            <textarea rows={8} value={json} onInput={(e) => setJson((e.target as HTMLTextAreaElement).value)} />
          </label>
          {jsonErr && (
            <p class="error" role="alert">
              {jsonErr}
            </p>
          )}
          <div class="fls-row">
            <button
              type="button"
              class="button button-small"
              onClick={() => {
                try {
                  const v: unknown = JSON.parse(json);
                  if (typeof v !== "object" || v === null || Array.isArray(v)) throw new Error("config must be an object");
                  props.onPatch(node.id, { config: v as Record<string, unknown> });
                  setJsonErr("");
                } catch (e) {
                  setJsonErr(`Invalid JSON: ${(e as Error).message}`);
                }
              }}
            >
              Apply config
            </button>
            <button type="button" class="button button-small" onClick={() => props.onDelete(node.id)}>
              Delete node
            </button>
          </div>
        </div>
      )}
    </section>
  );
}

function DiffPanel({ diff }: { diff: FlowDiff }) {
  const rows: [string, string[]][] = [
    ["Added nodes", diff.added_nodes ?? []],
    ["Removed nodes", diff.removed_nodes ?? []],
    ["Changed nodes", (diff.changed_nodes ?? []).map((c) => `${c.id} (${(c.fields ?? []).join(", ")})`)],
    ["Added edges", (diff.added_edges ?? []).map((e) => `${e.from} -${e.label}→ ${e.to}`)],
    ["Removed edges", (diff.removed_edges ?? []).map((e) => `${e.from} -${e.label}→ ${e.to}`)],
  ];
  const empty = rows.every(([, v]) => v.length === 0) && !diff.start_changed;
  return (
    <section class="fls-panel" aria-label="Diff" data-testid="fls-diff">
      <h2>Diff: active ↔ draft</h2>
      {empty ? (
        <p class="fls-dim">No changes.</p>
      ) : (
        <dl class="fls-diff">
          {diff.start_changed && (
            <>
              <dt>Start</dt>
              <dd>changed</dd>
            </>
          )}
          {rows
            .filter(([, v]) => v.length > 0)
            .map(([k, v]) => (
              <Fragment key={k}>
                <dt>{k}</dt>
                <dd>{v.join(" · ")}</dd>
              </Fragment>
            ))}
        </dl>
      )}
    </section>
  );
}

function Debugger(props: { flowId: string; view: DebugView | null; onView: (v: DebugView | null) => void; onError: (e: unknown) => void }) {
  const [customer, setCustomer] = useState("C-0042");
  const [ani, setAni] = useState("+41 44 *** ** 12");
  const [lang, setLang] = useState<string>("de");
  const [input, setInput] = useState("");
  const [steps, setSteps] = useState<DebugView["steps"]>([]);
  const v = props.view;
  const act = async (fn: () => Promise<DebugView>) => {
    try {
      const r = await fn();
      props.onView(r);
      setSteps(r.trace);
      if (r.error) props.onError(new Error(r.error));
    } catch (e) {
      props.onError(e);
    }
  };
  return (
    <section class="fls-panel" aria-label="Debugger" data-testid="fls-debugger">
      <h2>Debugger</h2>
      <form
        class="fls-form"
        onSubmit={(e) => {
          e.preventDefault();
          void act(() => flowsApi.debugStart(props.flowId, { call: { customer_id: customer, ani, language: lang } }));
        }}
      >
        <label class="fls-field">
          Customer
          <input value={customer} onInput={(e) => setCustomer((e.target as HTMLInputElement).value)} />
        </label>
        <label class="fls-field">
          Caller number (masked)
          <input value={ani} onInput={(e) => setAni((e.target as HTMLInputElement).value)} />
        </label>
        <label class="fls-field">
          Language
          <select value={lang} onChange={(e) => setLang((e.target as HTMLSelectElement).value)}>
            {LANGS.map((l) => (
              <option key={l} value={l}>
                {l}
              </option>
            ))}
          </select>
        </label>
        <button type="submit" class="button button-small">
          Start call
        </button>
      </form>
      {v && (
        <>
          <div class="fls-row">
            <button type="button" class="button button-small" disabled={v.done} onClick={() => void act(() => flowsApi.debugStep(props.flowId, v.session_id, "step"))}>
              Step
            </button>
            <button
              type="button"
              class="button button-small"
              disabled={v.done}
              onClick={() => void act(() => flowsApi.debugStep(props.flowId, v.session_id, "continue"))}
            >
              Continue
            </button>
            <input
              class="fls-dtmf"
              aria-label="DTMF or queue event"
              value={input}
              onInput={(e) => setInput((e.target as HTMLInputElement).value)}
            />
            <button
              type="button"
              class="button button-small"
              disabled={v.done || !input}
              onClick={() => void act(() => flowsApi.debugStep(props.flowId, v.session_id, "input", input))}
            >
              Input
            </button>
          </div>
          <p class="fls-dim" role="status">
            {v.done ? "Call finished." : `Next node: ${v.current_node || "—"}`}
          </p>
          <ol class="fls-steps" data-testid="fls-steps">
            {steps.map((s) => (
              <li key={s.step_number}>
                <strong>
                  #{s.step_number} {s.node}
                </strong>{" "}
                <code>{s.node_type}</code>
                {s.prompt_text && <q>{s.prompt_text}</q>}
                {s.effects && s.effects.length > 0 && <div class="fls-dim">effects: {s.effects.join(", ")}</div>}
                {s.vars_diff && Object.keys(s.vars_diff).length > 0 && <div class="fls-dim">vars: {JSON.stringify(s.vars_diff)}</div>}
                {s.action_response && (
                  <div class="fls-action">
                    {s.action_response.action_id}: HTTP {s.action_response.status} · {s.action_response.latency_ms} ms
                    {s.action_response.error && ` · ${s.action_response.error}`}
                    {s.action_response.outputs && <code> {JSON.stringify(s.action_response.outputs)}</code>}
                  </div>
                )}
                {s.waiting_for_input && <Chip tone="warn">waiting for input</Chip>}
                {s.waiting_in_queue && <Chip tone="warn">in queue</Chip>}
              </li>
            ))}
          </ol>
        </>
      )}
    </section>
  );
}
