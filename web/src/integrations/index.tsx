// /integrations — API docking, MOCK ONLY. Every Data Action, blueprint and
// webhook talks to the in-process host mock.hotline.internal: no socket, no
// egress, no cost. Secrets are write-only and shown as fingerprints.
import { useEffect, useMemo, useState } from "preact/hooks";

import {
  type ActionResponse,
  type DataAction,
  type FaultRequest,
  integrationsApi,
  type IntegrationsOverview,
  type MockCall,
  type WebhookDelivery,
} from "../api/v4.ts";
import { Chip, ErrorNote, PageHead, type Tone, useLoad } from "../workspace/ui.tsx";
import "./integrations.css";

const TEST_EVENTS = ["queue.sla_breach", "interaction.abandoned", "alert.fired", "queue.emergency_changed", "config.published"];

const deliveryTone = (state: string): Tone =>
  state === "delivered" ? "good" : state === "dead_lettered" || state === "dead" ? "bad" : "warn";

const breakerTone = (state: string): Tone => (state === "closed" ? "good" : state === "open" ? "bad" : "warn");

const time = (iso: string | number) =>
  new Date(typeof iso === "number" ? iso * 1000 : iso).toLocaleTimeString("de-CH", { timeZone: "Europe/Zurich" });

/** Default inputs for an action: its required fields with sample values. */
export function sampleInputs(action: DataAction | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [name, prop] of Object.entries(action?.input_schema?.properties ?? {})) {
    out[name] = prop.pattern?.includes("C-") ? "C-0042" : name.includes("email") ? "anna.muster@example.ch" : "";
  }
  return out;
}

function Tester({ overview, onDone }: { overview: IntegrationsOverview; onDone: () => void }) {
  const [actionId, setActionId] = useState(overview.actions[0]?.id ?? "");
  const action = overview.actions.find((a) => a.id === actionId);
  const [inputs, setInputs] = useState<Record<string, string>>(() => sampleInputs(action));
  const [result, setResult] = useState<{ response: ActionResponse; calls: MockCall[]; breaker: string } | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => setInputs(sampleInputs(action)), [actionId]);

  const run = async (e: Event) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      setResult(await integrationsApi.execute(actionId, inputs));
      onDone();
    } catch (err) {
      setError(err);
    }
    setBusy(false);
  };
  return (
    <section class="int-card" aria-labelledby="int-tester-title">
      <h2 id="int-tester-title">Data Action tester</h2>
      <form class="int-form" onSubmit={run}>
        <label>
          Action
          <select value={actionId} onChange={(e) => setActionId((e.target as HTMLSelectElement).value)}>
            {overview.actions.map((a) => (
              <option key={a.id} value={a.id}>
                {a.id} (v{a.version})
              </option>
            ))}
          </select>
        </label>
        {action && (
          <p class="int-mono">
            {action.method} {action.url_template}
          </p>
        )}
        {Object.keys(inputs).map((name) => (
          <label key={name}>
            {name}
            <input
              value={inputs[name] ?? ""}
              onInput={(e) => setInputs({ ...inputs, [name]: (e.target as HTMLInputElement).value })}
            />
          </label>
        ))}
        <div>
          <button type="submit" class="button button-primary" disabled={busy || !actionId}>
            Execute against mock
          </button>
        </div>
      </form>
      <ErrorNote error={error} />
      {result && (
        <div class="int-result" data-testid="int-result">
          <p>
            <Chip tone={result.response.status >= 200 && result.response.status < 300 ? "good" : "bad"}>
              HTTP {result.response.status || "error"}
            </Chip>{" "}
            {result.response.latency_ms} ms · breaker <Chip tone={breakerTone(result.breaker)}>{result.breaker}</Chip>
          </p>
          {result.response.error && <p class="int-mono">{result.response.error}</p>}
          <pre class="int-pre">{JSON.stringify(result.response.outputs ?? {}, null, 2)}</pre>
          <table class="int-table">
            <caption>Mock calls (retries included)</caption>
            <thead>
              <tr>
                <th scope="col">Method</th>
                <th scope="col">URL</th>
                <th scope="col">Status</th>
                <th scope="col">Latency</th>
                <th scope="col">Fault</th>
              </tr>
            </thead>
            <tbody>
              {result.calls.map((c, i) => (
                <tr key={i}>
                  <td>{c.method}</td>
                  <td class="int-mono">{c.url}</td>
                  <td>{c.status}</td>
                  <td>{c.latency_ms} ms</td>
                  <td>{c.fault ?? ""}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function Faults({ overview }: { overview: IntegrationsOverview }) {
  const [path, setPath] = useState(overview.blueprints[0]?.base_path ?? "/");
  const [status, setStatus] = useState("500");
  const [latency, setLatency] = useState("0");
  const [timeout, setTimeoutFlag] = useState(false);
  const [broken, setBroken] = useState(false);
  const [note, setNote] = useState("");
  const [error, setError] = useState<unknown>(null);
  const send = async (clear: boolean) => {
    setError(null);
    const body: FaultRequest = { path_prefix: path, clear };
    if (!clear) {
      if (status !== "none") body.status = Number(status);
      body.latency_ms = Number(latency) || 0;
      body.timeout = timeout;
      body.malformed_json = broken;
    }
    try {
      await integrationsApi.fault(body);
      setNote(clear ? `Cleared faults on ${path}` : `Fault armed on ${path}`);
    } catch (err) {
      setError(err);
    }
  };
  return (
    <section class="int-card" aria-labelledby="int-fault-title">
      <h2 id="int-fault-title">Fault injection</h2>
      <div class="int-form">
        <label>
          Path
          <select value={path} onChange={(e) => setPath((e.target as HTMLSelectElement).value)}>
            {overview.blueprints.map((b) => (
              <option key={b.id} value={b.base_path}>
                {b.vendor}: {b.base_path}
              </option>
            ))}
            <option value="/hooks/noc-pager">Webhook: /hooks/noc-pager</option>
          </select>
        </label>
        <label>
          HTTP status
          <select value={status} onChange={(e) => setStatus((e.target as HTMLSelectElement).value)}>
            {["none", "429", "500", "503"].map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
        </label>
        <label>
          Latency (ms)
          <input type="number" min="0" max="5000" step="100" value={latency} onInput={(e) => setLatency((e.target as HTMLInputElement).value)} />
        </label>
        <label class="int-check">
          <input type="checkbox" checked={timeout} onChange={() => setTimeoutFlag(!timeout)} /> Timeout
        </label>
        <label class="int-check">
          <input type="checkbox" checked={broken} onChange={() => setBroken(!broken)} /> Broken JSON
        </label>
        <div class="int-row">
          <button type="button" class="button button-small" onClick={() => send(false)}>
            Arm fault
          </button>
          <button type="button" class="button button-small" onClick={() => send(true)}>
            Clear
          </button>
        </div>
        {note && <p role="status">{note}</p>}
        <ErrorNote error={error} />
      </div>
    </section>
  );
}

function Webhooks({ tick, onChange }: { tick: number; onChange: () => void }) {
  const hooks = useLoad((signal) => integrationsApi.webhooks({ signal }), [tick]);
  const dlq = useLoad((signal) => integrationsApi.dlq({ signal }), [tick]);
  const [event, setEvent] = useState(TEST_EVENTS[0] as string);
  const [open, setOpen] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const act = async (fn: () => Promise<unknown>) => {
    setError(null);
    try {
      await fn();
      onChange();
    } catch (err) {
      setError(err);
    }
  };
  const row = (d: WebhookDelivery) => (
    <>
      <tr key={d.id}>
        <td>{time(d.timestamp)}</td>
        <td>{d.event}</td>
        <td>{d.subscription_id}</td>
        <td>
          <Chip tone={deliveryTone(d.state)}>{d.state}</Chip>
        </td>
        <td>{d.attempts}</td>
        <td>{d.last_status ?? ""}</td>
        <td>
          <button type="button" class="button button-small" aria-expanded={open === d.id} onClick={() => setOpen(open === d.id ? null : d.id)}>
            {open === d.id ? "Hide" : "Inspect"}
          </button>
        </td>
      </tr>
      {open === d.id && (
        <tr key={`${d.id}-detail`}>
          <td colSpan={7}>
            <p class="int-mono">X-Hotline-Delivery: {d.id}</p>
            <p class="int-mono">X-Hotline-Timestamp: {d.timestamp}</p>
            <p class="int-mono">X-Hotline-Signature: {d.signature_header}</p>
            <pre class="int-pre">{d.payload}</pre>
          </td>
        </tr>
      )}
    </>
  );
  return (
    <section class="int-card int-wide" aria-labelledby="int-hooks-title">
      <h2 id="int-hooks-title">Webhooks (HMAC-SHA256 signed)</h2>
      <ErrorNote error={hooks.error ?? error} />
      <ul class="int-subs">
        {(hooks.data?.subscriptions ?? []).map(({ subscription: s, label }) => (
          <li key={s.id}>
            <strong>{label}</strong> <span class="int-mono">{s.url}</span> · seq {s.sequence} · secret{" "}
            <span class="int-mono">{s.secret_fingerprint}</span>
          </li>
        ))}
      </ul>
      <div class="int-row">
        <label>
          Event
          <select value={event} onChange={(e) => setEvent((e.target as HTMLSelectElement).value)}>
            {TEST_EVENTS.map((ev) => (
              <option key={ev} value={ev}>
                {ev}
              </option>
            ))}
          </select>
        </label>
        <button type="button" class="button button-small" onClick={() => act(() => integrationsApi.testWebhook(event))}>
          Send test event
        </button>
      </div>
      <div class="int-scroll">
        <table class="int-table" data-testid="int-deliveries">
          <caption>Delivery log (newest first; 8 attempts with backoff, then dead-letter queue)</caption>
          <thead>
            <tr>
              <th scope="col">Time</th>
              <th scope="col">Event</th>
              <th scope="col">Subscriber</th>
              <th scope="col">State</th>
              <th scope="col">Attempts</th>
              <th scope="col">Last</th>
              <th scope="col">Detail</th>
            </tr>
          </thead>
          <tbody>{(hooks.data?.deliveries ?? []).slice(0, 40).map(row)}</tbody>
        </table>
      </div>
      <h3>
        Dead-letter queue <Chip tone={(dlq.data?.length ?? 0) > 0 ? "bad" : "good"}>{dlq.data?.length ?? 0}</Chip>
      </h3>
      {(dlq.data?.length ?? 0) > 0 && (
        <>
          <button type="button" class="button button-small" onClick={() => act(() => integrationsApi.replay())}>
            Replay all
          </button>
          <ul class="int-subs" data-testid="int-dlq">
            {(dlq.data ?? []).map((d) => (
              <li key={d.id}>
                {d.event} → {d.subscription_id} ({d.attempts} attempts, last {d.last_status ?? d.last_error ?? "error"}){" "}
                <button type="button" class="button button-small" onClick={() => act(() => integrationsApi.replay(d.id))}>
                  Replay
                </button>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

export function Page() {
  const [tick, setTick] = useState(0);
  const overview = useLoad((signal) => integrationsApi.overview({ signal }), [tick]);
  const [rotating, setRotating] = useState<string | null>(null);
  useEffect(() => {
    const id = setInterval(() => !document.hidden && setTick((n) => n + 1), 5_000);
    return () => clearInterval(id);
  }, []);
  const ov = overview.data;
  const actionsBy = useMemo(() => {
    const m: Record<string, number> = {};
    for (const a of ov?.actions ?? []) m[a.integration_id] = (m[a.integration_id] ?? 0) + 1;
    return m;
  }, [ov]);
  const rotate = async (id: string) => {
    setRotating(id);
    await integrationsApi.rotate(id).catch(() => undefined);
    setRotating(null);
    setTick((n) => n + 1);
  };

  return (
    <div class="int-shell">
      <PageHead title="API docking">
        Data Actions, blueprints and signed webhooks against a mock responder inside the process.
      </PageHead>
      <p class="int-banner" data-testid="int-banner">
        <strong>Mock only</strong> · host <span class="int-mono">{ov?.mock_host ?? "mock.hotline.internal"}</span> · no network egress ·
        CHF 0
      </p>
      <ErrorNote error={overview.error} />
      {ov && (
        <>
          <ul class="int-blueprints" aria-label="Blueprints">
            {ov.blueprints.map((b) => (
              <li key={b.id} class="int-card">
                <h2>{b.vendor}</h2>
                <p>{b.name}</p>
                <p class="int-mono">{b.base_path}</p>
                <p>
                  {actionsBy[b.id] ?? 0} action(s) · breaker <Chip tone={breakerTone(ov.breakers[b.id] ?? "closed")}>{ov.breakers[b.id] ?? "closed"}</Chip>
                </p>
                <p class="int-small">{b.description}</p>
              </li>
            ))}
          </ul>
          <div class="int-grid">
            <Tester overview={ov} onDone={() => setTick((n) => n + 1)} />
            <Faults overview={ov} />
          </div>
          <section class="int-card" aria-labelledby="int-secrets-title">
            <h2 id="int-secrets-title">Auth profiles (write-only secrets)</h2>
            <table class="int-table">
              <caption>Only fingerprints leave the server; rotation bumps the version.</caption>
              <thead>
                <tr>
                  <th scope="col">Profile</th>
                  <th scope="col">Type</th>
                  <th scope="col">Backend</th>
                  <th scope="col">Fingerprint</th>
                  <th scope="col">Version</th>
                  <th scope="col">Action</th>
                </tr>
              </thead>
              <tbody>
                {ov.secrets.map((p) => (
                  <tr key={p.id}>
                    <th scope="row">{p.name}</th>
                    <td>{p.type}</td>
                    <td>{p.backend}</td>
                    <td class="int-mono">{p.fingerprint}</td>
                    <td>v{p.version}</td>
                    <td>
                      <button type="button" class="button button-small" disabled={rotating === p.id} onClick={() => rotate(p.id)}>
                        Rotate
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
        </>
      )}
      <Webhooks tick={tick} onChange={() => setTick((n) => n + 1)} />
    </div>
  );
}
