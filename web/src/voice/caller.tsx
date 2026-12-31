// "Call as…": picks the identity of the person at the microphone and shows
// their private notes. Deliberately not part of Customer 360, which holds only
// what the AI has been allowed to see.
import { useEffect, useState } from "preact/hooks";

import { crm, type Customer, type CustomerOverview } from "../api/crm.ts";
import { formatCHF } from "../format.ts";
import { Chip, ErrorNote, humanize, toneOf } from "../workspace/ui.tsx";
import { groupCallers, isDue, scriptFor, SEED_BIRTH_DATES, type Script } from "./callers.ts";

export interface CallerChoice {
  callers: Customer[];
  /** Empty for the unidentified caller. */
  callerId: string;
  pick: (id: string) => void;
  sheet: CustomerOverview | null;
  /** Null while the data of the caller is on its way. */
  script: Script | null;
  error: unknown;
}

/** Customers of the CRM and the data of the chosen one. */
export function useCaller(): CallerChoice {
  const [callers, setCallers] = useState<Customer[]>([]);
  const [callerId, setCallerId] = useState("");
  const [sheet, setSheet] = useState<CustomerOverview | null>(null);
  const [error, setError] = useState<unknown>(null);

  useEffect(() => {
    let gone = false;
    crm.searchCustomers("", 50).then(
      ({ items }) => {
        if (gone) return;
        setCallers(items);
        // Start as somebody Nina can verify, unless a choice was made already.
        setCallerId((id) => id || (groupCallers(items).showcase[0]?.id ?? ""));
      },
      (err: unknown) => !gone && setError(err),
    );
    return () => void (gone = true);
  }, []);

  useEffect(() => {
    setSheet(null);
    if (!callerId) return;
    let gone = false;
    setError(null);
    crm.customer(callerId).then(
      (data) => !gone && setSheet(data),
      (err: unknown) => !gone && setError(err),
    );
    return () => void (gone = true);
  }, [callerId]);

  const current = sheet?.customer.id === callerId ? sheet : null;
  return { callers, callerId, pick: setCallerId, sheet: current, script: callerId && !current ? null : scriptFor(current), error };
}

export function CallerPicker({ choice, disabled }: { choice: CallerChoice; disabled: boolean }) {
  const { showcase, others } = groupCallers(choice.callers);
  const option = (c: Customer) => (
    <option key={c.id} value={c.id}>
      {c.name} · {c.city} ({c.id})
    </option>
  );
  return (
    <label class="voice-caller-pick">
      <span>Call as…</span>
      <select value={choice.callerId} disabled={disabled} onChange={(e) => choice.pick(e.currentTarget.value)}>
        <option value="">Unidentified / anonymous caller</option>
        {showcase.length > 0 && <optgroup label="Showcase callers">{showcase.map(option)}</optgroup>}
        {others.length > 0 && <optgroup label="All CRM customers">{others.map(option)}</optgroup>}
      </select>
    </label>
  );
}

export function CheatSheet({ choice, canSend, onSend }: { choice: CallerChoice; canSend: boolean; onSend: (text: string) => void }) {
  const { callerId, sheet, script, error } = choice;
  const [copied, setCopied] = useState("");
  useEffect(() => setCopied(""), [callerId]);

  const copy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied("Copied");
    } catch {
      setCopied(text); // no clipboard (plain HTTP): show it, to copy by hand
    }
  };
  const due = sheet?.invoices.filter(isDue) ?? [];

  return (
    <section class="voice-sheet" aria-labelledby="voice-sheet-title" data-testid="voice-cheat-sheet">
      <header class="voice-sheet-head">
        <h2 id="voice-sheet-title">Caller Cheat-Sheet (only you see this)</h2>
        <p>Your notes for playing the caller. Nina (L1) sees none of it: she has to ask, and to verify you in the CRM.</p>
      </header>
      <ErrorNote error={error} />
      {!callerId && <p>You call without a name. Nina can help in general, but opens no account until you identify yourself.</p>}
      {callerId && !sheet && !error && <p>Loading your notes…</p>}
      {sheet && (
        <dl class="facts">
          <div>
            <dt>Name</dt>
            <dd>{sheet.customer.name}</dd>
          </div>
          <div>
            <dt>Customer ID</dt>
            <dd>{sheet.customer.id}</dd>
          </div>
          <div class="voice-sheet-key">
            <dt>Postcode (PLZ)</dt>
            <dd>{sheet.customer.postal_code ?? "Not on file"}</dd>
          </div>
          <div class="voice-sheet-key">
            <dt>Date of birth</dt>
            <dd>{SEED_BIRTH_DATES[callerId] ?? "Not shown by the CRM"}</dd>
          </div>
          <div>
            <dt>Contracts</dt>
            <dd>
              <ul>
                {sheet.contracts
                  .filter((c) => c.status !== "terminated")
                  .map((c) => (
                    <li key={c.id}>
                      {c.product} ({formatCHF(c.monthly_rappen)}/mo)
                    </li>
                  ))}
              </ul>
            </dd>
          </div>
          <div>
            <dt>Devices</dt>
            <dd>
              <ul>
                {sheet.devices.map((d) => (
                  <li key={d.id}>
                    {d.model} <Chip tone={toneOf(d.status)}>{humanize(d.status)}</Chip>
                  </li>
                ))}
              </ul>
            </dd>
          </div>
          <div>
            <dt>Open and overdue invoices</dt>
            <dd>
              {due.length === 0 ? (
                "None"
              ) : (
                <ul>
                  {due.map((i) => (
                    <li key={i.id}>
                      {i.period}: {formatCHF(i.amount_rappen)} <Chip tone={toneOf(i.status)}>{humanize(i.status)}</Chip>
                    </li>
                  ))}
                </ul>
              )}
            </dd>
          </div>
        </dl>
      )}
      {script && (
        <div class="actions">
          <button type="button" class="button button-small" disabled={!canSend} onClick={() => onSend(script.opening)}>
            Send opening line
          </button>
          {script.verification && (
            <button type="button" class="button button-small" onClick={() => void copy(script.verification!)}>
              Copy verification reply
            </button>
          )}
          <span role="status">{copied}</span>
        </div>
      )}
    </section>
  );
}
