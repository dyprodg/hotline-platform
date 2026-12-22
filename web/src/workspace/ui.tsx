// Pieces the CRM pages share: loading state, errors, policy traces, status
// chips and line icons. A chunk of its own, loaded with the first CRM page.
import type { ComponentChildren } from "preact";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";

import { describeError, type PolicyTraceEntry } from "../api/crm.ts";
import { formatCHF, formatCount } from "../format.ts";

export interface Loaded<T> {
  data: T | null;
  error: unknown;
  loading: boolean;
  reload: () => void;
}

/** Runs a load on mount and whenever deps change; stale answers are dropped. */
export function useLoad<T>(load: (signal: AbortSignal) => Promise<T>, deps: unknown[]): Loaded<T> {
  const [state, setState] = useState<{ data: T | null; error: unknown; loading: boolean }>({
    data: null,
    error: null,
    loading: true,
  });
  const [round, setRound] = useState(0);
  const loadRef = useRef(load);
  loadRef.current = load;
  useEffect(() => {
    const abort = new AbortController();
    setState((s) => ({ ...s, loading: true }));
    loadRef.current(abort.signal).then(
      (data) => !abort.signal.aborted && setState({ data, error: null, loading: false }),
      (error: unknown) => !abort.signal.aborted && setState((s) => ({ ...s, error, loading: false })),
    );
    return () => abort.abort();
  }, [...deps, round]);
  const reload = useCallback(() => setRound((n) => n + 1), []);
  return { ...state, reload };
}

/** A failed call, said plainly. */
export function ErrorNote({ error }: { error: unknown }) {
  if (!error) return null;
  return (
    <p class="error" role="alert">
      {describeError(error)}
    </p>
  );
}

export function formatTraceValue(unit: string, value: number): string {
  switch (unit) {
    case "rappen":
      return formatCHF(value);
    case "percent":
      return `${formatCount(value)}%`;
    case "bool":
      return value ? "yes" : "no";
    default:
      return formatCount(value);
  }
}

const RESULT_LABEL: Record<string, string> = { allow: "Allowed", escalate: "Escalated", deny: "Denied" };

/** The rules a decision went through: limit against requested. */
export function TraceTable({ trace, caption }: { trace: PolicyTraceEntry[]; caption: string }) {
  if (trace.length === 0) return <p class="empty">No policy rule applied.</p>;
  return (
    <div class="table-box" role="region" aria-label={caption} tabIndex={0}>
      <table class="trace" data-testid="trace">
        <caption>{caption}</caption>
        <thead>
          <tr>
            <th scope="col">Rule</th>
            <th scope="col">Limit</th>
            <th scope="col">Requested</th>
            <th scope="col">Result</th>
          </tr>
        </thead>
        <tbody>
          {trace.map((t, i) => (
            <tr key={`${t.rule}-${i}`}>
              <th scope="row">
                <code>{t.rule}</code>
              </th>
              <td>{formatTraceValue(t.unit, t.limit)}</td>
              <td class={t.requested > t.limit ? "over" : ""}>{formatTraceValue(t.unit, t.requested)}</td>
              <td>
                <Chip tone={t.result === "allow" ? "good" : t.result === "deny" ? "bad" : "warn"}>
                  {RESULT_LABEL[t.result] ?? t.result}
                </Chip>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export type Tone = "good" | "warn" | "bad" | "neutral";

/** Status as text plus a coloured mark; the colour is never the only cue. */
export function Chip({ tone, children }: { tone: Tone; children: ComponentChildren }) {
  return (
    <span class={`chip chip-${tone}`}>
      <span class="chip-mark" aria-hidden="true" />
      {children}
    </span>
  );
}

export const toneOf = (status: string): Tone => {
  switch (status) {
    case "online":
    case "active":
    case "paid":
    case "credited":
    case "pass":
    case "ok":
    case "approved":
    case "confirmed":
    case "draft":
    case "allow":
      return "good";
    case "degraded":
    case "warn":
    case "open":
    case "pending_l2":
    case "pending_cancellation":
    case "escalated":
    case "ending":
    case "disputed":
    case "reminder_1":
    case "reminder_2":
    case "verification_required":
      return "warn";
    case "offline":
    case "fail":
    case "overdue":
    case "denied":
    case "rejected":
    case "suspended":
    case "terminated":
    case "cancelled":
    case "deprovisioned":
    case "dunning_suspended":
    case "terminated_by_provider":
    case "inactive":
    case "deny":
      return "bad";
    default:
      return "neutral";
  }
};

/** "pending_l2" as "Pending L2". */
export function humanize(value: string): string {
  const text = value.replace(/_l2$/, " L2").replaceAll("_", " ");
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** Parses a CHF decimal string ("59.90" or "-10") into integer Rappen, or NaN. */
export function chfToRappen(raw: string): number {
  const cleaned = raw.trim().replaceAll("'", "").replaceAll("’", "").replace(",", ".");
  if (!cleaned) return Number.NaN;
  const n = Number(cleaned);
  return Number.isFinite(n) ? Math.round(n * 100) : Number.NaN;
}

const PATHS: Record<string, string> = {
  router: "M3 14h18v5H3zM7 14l3-6M17 14l-3-6M6.5 16.5h.01M10 16.5h.01",
  tv_box: "M3 5h18v11H3zM8 20h8M12 16v4",
  ont: "M5 4h14v16H5zM9 8h6M9 12h6M12 16h.01",
  sim: "M7 3h7l4 4v14H7zM10 11h5v6h-5z",
  search: "M10.5 17a6.5 6.5 0 1 0 0-13 6.5 6.5 0 0 0 0 13zM15.5 15.5 20 20",
  check: "M5 12.5l4.5 4.5L19 7.5",
  shield: "M12 3l7 3v6c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9V6z",
  chain: "M10 14a4 4 0 0 0 5.6 0l3-3a4 4 0 0 0-5.6-5.6l-1 1M14 10a4 4 0 0 0-5.6 0l-3 3a4 4 0 0 0 5.6 5.6l1-1",
  phone: "M5 4h4l2 5-2.5 1.5a11 11 0 0 0 5 5L15 13l5 2v4a2 2 0 0 1-2 2A16 16 0 0 1 3 6a2 2 0 0 1 2-2",
  tool: "M14.5 5.5a4 4 0 0 0-5 5L4 16l4 4 5.5-5.5a4 4 0 0 0 5-5l-2.5 2.5-2.5-.5-.5-2.5z",
  plus: "M12 5v14M5 12h14",
  edit: "M4 20h4l10.5-10.5a2.1 2.1 0 0 0-3-3L5 17v3z",
  clock: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 7v5l3 2",
  receipt: "M6 3h12v18l-3-2-3 2-3-2-3 2V3zM9 8h6M9 12h6M9 16h4",
  user: "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 20a8 8 0 0 1 16 0",
  tag: "M4 11V4h7l9 9-7 7-9-9zM8.5 8.5h.01",
  download: "M12 4v11M8 11l4 4 4-4M4 19h16",
  warn: "M12 4 3 20h18L12 4zM12 10v4M12 17h.01",
};

/** A crisp line icon; decorative, so hidden from assistive technology. */
export function Icon({ name, size = 20 }: { name: string; size?: number }) {
  return (
    <svg class="icon" width={size} height={size} viewBox="0 0 24 24" aria-hidden="true" focusable="false">
      <path d={PATHS[name] ?? PATHS["tool"]} />
    </svg>
  );
}

/** A page heading in the workspace style. */
export function PageHead({ title, children }: { title: string; children?: ComponentChildren }) {
  return (
    <header class="page-head">
      <h1 tabIndex={-1}>{title}</h1>
      {children && <div class="page-lede">{children}</div>}
    </header>
  );
}

/** Accessible native modal dialog with jsdom fallback and Escape handling. */
export function Modal({
  title,
  id,
  testId,
  wide,
  onClose,
  children,
}: {
  title: string;
  id: string;
  testId?: string | undefined;
  wide?: boolean | undefined;
  onClose: () => void;
  children: ComponentChildren;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const closed = useRef(false);
  const finish = () => {
    if (closed.current) return;
    closed.current = true;
    onClose();
  };
  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) {
      if (typeof d.showModal === "function") d.showModal();
      else d.setAttribute("open", "");
    }
  }, []);
  return (
    <dialog
      ref={ref}
      class={wide ? "dialog dialog-wide" : "dialog"}
      aria-labelledby={id}
      data-testid={testId}
      onClose={finish}
      onCancel={(e) => {
        e.preventDefault();
        ref.current?.close?.();
        finish();
      }}
    >
      <div class="dialog-head">
        <h2 id={id}>{title}</h2>
        <button
          type="button"
          class="button button-small"
          aria-label={`Close ${title}`}
          onClick={() => {
            ref.current?.close?.();
            finish();
          }}
        >
          Close
        </button>
      </div>
      {children}
    </dialog>
  );
}
