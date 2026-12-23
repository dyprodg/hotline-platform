// L1 Auto-Resolve: human-in-the-loop Decision Preview with Accept / Deny.
// The preview is computed on demand (never on page load) so no LLM spend
// happens unless an agent asks for it. No inline styles: the confidence bar
// uses stepped CSS classes, so the page stays within `style-src 'self'`.
import { useState } from "preact/hooks";

import {
  type AutoResolveAction,
  type AutoResolvePreview,
  type AutoResolveRisk,
  inboxApi,
  type Ticket,
} from "../api/inbox.ts";
import { formatCHF } from "../format.ts";
import { Chip, humanize, type Tone } from "../workspace/ui.tsx";

const ACTION_LABELS: Record<AutoResolveAction, string> = {
  resolve_with_reply: "Reply & resolve",
  credit_and_resolve: "Goodwill credit & resolve",
  escalate_l2: "Escalate to 2nd level",
};

const RISK_TONES: Record<AutoResolveRisk, Tone> = { low: "good", medium: "warn", high: "bad" };

/** Rounds a confidence to the 5 % step of its bar class (ar-w-0 … ar-w-100). */
export function confidenceStep(confidence: number): number {
  if (!Number.isFinite(confidence)) return 0;
  return Math.max(0, Math.min(100, Math.round(confidence / 5) * 5));
}

/** The mode pill: zero-cost simulation or a live, budget-gated LLM call. */
export function modeLabel(p: Pick<AutoResolvePreview, "mode">): string {
  return p.mode === "live_llm" ? "Live LLM" : "Simulated · 0 CHF";
}

function shortHash(hash?: string): string {
  return hash ? hash.slice(0, 12) : "";
}

export function AutoResolveCard({
  ticket,
  onUpdated,
  onError,
}: {
  ticket: Ticket;
  onUpdated: (t: Ticket, toast?: string) => void;
  onError: (err: unknown) => void;
}) {
  const [preview, setPreview] = useState<AutoResolvePreview | null>(null);
  const [busy, setBusy] = useState(false);
  const [denying, setDenying] = useState(false);
  const [reason, setReason] = useState("");

  const resolved = ticket.status === "resolved";
  const pending = preview?.status === "pending";

  const analyze = async () => {
    setBusy(true);
    try {
      setPreview(await inboxApi.autoResolvePreview(ticket.id));
      setDenying(false);
      setReason("");
    } catch (err) {
      onError(err);
    } finally {
      setBusy(false);
    }
  };

  const decide = async (decision: "accept" | "deny") => {
    if (!preview) return;
    if (decision === "deny" && !reason.trim()) return;
    setBusy(true);
    try {
      const note = reason.trim();
      const res = await inboxApi.autoResolveDecision(
        ticket.id,
        note ? { decision, reason: note, preview_id: preview.id } : { decision, preview_id: preview.id },
      );
      setPreview(res.preview);
      setDenying(false);
      const msg =
        decision === "accept"
          ? `Accepted ${res.preview.id}: ${ACTION_LABELS[res.preview.action]} · audit #${res.audit.seq}.`
          : `Denied ${res.preview.id}: ticket stays open for manual handling · audit #${res.audit.seq}.`;
      onUpdated(res.ticket, msg);
    } catch (err) {
      onError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section class="inbox-pane ar-card" aria-label="L1 auto-resolve decision preview" data-testid="auto-resolve-card">
      <header class="inbox-pane-head">
        <h2>L1 Auto-Resolve</h2>
        {preview && (
          <span class={`ar-pill ar-pill-${preview.mode}`} data-testid="ar-mode">
            {modeLabel(preview)}
          </span>
        )}
      </header>
      <div class="inbox-card-body">
        {!preview ? (
          <div class="ar-intro">
            <p class="muted">
              Policy-checked decision preview: summary, confidence, segment Kulanz cap and the exact reply. Nothing
              changes until you accept.
            </p>
            <button
              type="button"
              class="button button-primary"
              disabled={busy || resolved}
              data-testid="ar-analyze"
              onClick={() => void analyze()}
            >
              {busy ? "Analyzing…" : resolved ? "Ticket resolved" : "Preview decision"}
            </button>
          </div>
        ) : (
          <>
            <div class="ar-badges">
              <span class={`ar-tier ar-tier-${preview.tier}`} data-testid="ar-tier">
                {preview.tier_label}
              </span>
              <span class="ar-temper">{humanize(preview.temper)}</span>
              <Chip tone={RISK_TONES[preview.risk]}>Risk {preview.risk}</Chip>
            </div>

            <p class="inbox-summary" data-testid="ar-summary">
              {preview.summary}
            </p>

            <dl class="inbox-triage-grid">
              <div>
                <dt>Intent</dt>
                <dd>{humanize(preview.intent)}</dd>
              </div>
              <div>
                <dt>Sentiment</dt>
                <dd>{humanize(preview.sentiment)}</dd>
              </div>
              <div>
                <dt>Verdict</dt>
                <dd data-testid="ar-verdict">
                  {preview.verdict === "auto_resolve_l1" ? "Auto-resolve L1" : "Escalate L2"}
                </dd>
              </div>
              <div>
                <dt>Reply language</dt>
                <dd>{preview.language.toUpperCase()}</dd>
              </div>
            </dl>

            <div class="inbox-confidence">
              <div class="inbox-confidence-head">
                <span>Confidence · tier threshold {preview.min_confidence}%</span>
                <strong data-testid="ar-confidence">{preview.confidence}%</strong>
              </div>
              <div
                class="ar-meter"
                role="meter"
                aria-label="Auto-resolve confidence"
                aria-valuenow={preview.confidence}
                aria-valuemin={0}
                aria-valuemax={100}
              >
                <span
                  class={`ar-meter-fill ar-w-${confidenceStep(preview.confidence)} ${
                    preview.confidence >= preview.min_confidence ? "ar-meter-ok" : "ar-meter-low"
                  }`}
                />
                <span class={`ar-meter-mark ar-at-${confidenceStep(preview.min_confidence)}`} aria-hidden="true" />
              </div>
            </div>

            <div class="ar-decision" data-testid="ar-decision">
              <div class="ar-decision-row">
                <span>Action</span>
                <strong data-testid="ar-action">{ACTION_LABELS[preview.action]}</strong>
              </div>
              <div class="ar-decision-row">
                <span>Goodwill credit</span>
                <strong data-testid="ar-credit">
                  {preview.proposed_credit_rappen > 0 ? formatCHF(preview.proposed_credit_rappen) : "None"}
                  <small> / cap {formatCHF(preview.tier_cap_rappen)}</small>
                </strong>
              </div>
              {preview.requested_credit_rappen > preview.tier_cap_rappen && (
                <p class="ar-warn" role="note">
                  Requested {formatCHF(preview.requested_credit_rappen)} exceeds the {preview.tier_label} cap — routed to
                  2nd level.
                </p>
              )}
              <div class="ar-reply-head">Exact reply to the customer</div>
              <pre class="ar-reply" data-testid="ar-reply">
                {preview.proposed_reply}
              </pre>
              {preview.reasons.length > 0 && (
                <ul class="ar-reasons" aria-label="Policy reasons">
                  {preview.reasons.map((r) => (
                    <li key={r}>{r}</li>
                  ))}
                </ul>
              )}
              <p class="ar-gate muted">{preview.gate_message}</p>
            </div>

            {pending && !denying && (
              <div class="ar-buttons">
                <button
                  type="button"
                  class="button button-primary ar-accept"
                  disabled={busy}
                  data-testid="ar-accept"
                  onClick={() => void decide("accept")}
                >
                  {busy ? "Executing…" : "Accept"}
                </button>
                <button
                  type="button"
                  class="button ar-deny"
                  disabled={busy}
                  data-testid="ar-deny"
                  onClick={() => setDenying(true)}
                >
                  Deny
                </button>
              </div>
            )}

            {pending && denying && (
              <div class="ar-deny-box">
                <label for={`ar-reason-${preview.id}`}>Reason for the denial (journaled)</label>
                <textarea
                  id={`ar-reason-${preview.id}`}
                  class="ar-reason"
                  rows={2}
                  maxLength={500}
                  value={reason}
                  data-testid="ar-reason"
                  onInput={(e) => setReason((e.target as HTMLTextAreaElement).value)}
                />
                <div class="ar-buttons">
                  <button
                    type="button"
                    class="button button-primary"
                    disabled={busy || !reason.trim()}
                    data-testid="ar-deny-confirm"
                    onClick={() => void decide("deny")}
                  >
                    Confirm deny
                  </button>
                  <button type="button" class="button" disabled={busy} onClick={() => setDenying(false)}>
                    Cancel
                  </button>
                </div>
              </div>
            )}

            {!pending && (
              <div class={`ar-outcome ar-outcome-${preview.status}`} role="status" data-testid="ar-outcome">
                <strong>{humanize(preview.status)}</strong>
                {preview.decided_by && <> by {preview.decided_by}</>}
                {preview.audit_seq ? (
                  <>
                    {" "}
                    · audit #{preview.audit_seq} <code>{shortHash(preview.audit_hash)}</code>
                  </>
                ) : null}
                {preview.decision_reason && <div class="muted">{preview.decision_reason}</div>}
              </div>
            )}

            {!resolved && (
              <button
                type="button"
                class="button button-small"
                disabled={busy}
                data-testid="ar-refresh"
                onClick={() => void analyze()}
              >
                {pending ? "Re-analyze" : "New preview"}
              </button>
            )}
          </>
        )}
      </div>
    </section>
  );
}
