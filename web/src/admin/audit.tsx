// Hash-chained audit log explorer with live chain verification, filters,
// expandable redacted JSON payload inspector, and JSON / CSV exports.
import { useEffect, useMemo, useState } from "preact/hooks";

import { type AuditEntry, type AuditVerifyResult, crm } from "../api/crm.ts";
import { formatMoment } from "../format.ts";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, Icon, useLoad } from "../workspace/ui.tsx";

const FORMULA = /^[=+\-@\t\r]/;

/** Escapes one CSV field and neutralises spreadsheet formula prefixes. */
export function csvCell(raw: string): string {
  const safe = FORMULA.test(raw) ? `'${raw}` : raw;
  return `"${safe.replaceAll('"', '""')}"`;
}

/** Builds a downloadable CSV string for filtered audit entries. */
export function auditToCSV(entries: AuditEntry[]): string {
  const header = ["seq", "ts", "actor", "kind", "prev", "hash", "payload"].join(",");
  const rows = entries.map((e) =>
    [
      String(e.seq),
      csvCell(e.ts),
      csvCell(e.actor),
      csvCell(e.kind),
      csvCell(e.prev),
      csvCell(e.hash),
      csvCell(JSON.stringify(e.payload ?? {})),
    ].join(","),
  );
  return [header, ...rows].join("\n");
}

function downloadBlob(filename: string, content: string, mime: string) {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function AuditExplorer({ refreshKey }: { refreshKey: number }) {
  const audit = useLoad((signal) => crm.audit(200, { signal }), [refreshKey]);
  const [verify, setVerify] = useState<AuditVerifyResult | null>(null);
  const [verifyError, setVerifyError] = useState<unknown>(null);
  const [verifying, setVerifying] = useState(false);
  const [kindFilter, setKindFilter] = useState("");
  const [actorFilter, setActorFilter] = useState("");
  const [search, setSearch] = useState("");
  const [expanded, setExpanded] = useState<Record<number, boolean>>({});

  const runVerify = async () => {
    setVerifying(true);
    setVerifyError(null);
    try {
      setVerify(await crm.verifyAudit());
      audit.reload();
    } catch (e) {
      setVerifyError(e);
    } finally {
      setVerifying(false);
    }
  };

  useEffect(() => {
    const abort = new AbortController();
    crm
      .verifyAudit({ signal: abort.signal })
      .then(
        (res) => !abort.signal.aborted && setVerify(res),
        (err) => !abort.signal.aborted && setVerifyError(err),
      );
    return () => abort.abort();
  }, [refreshKey]);

  const all = useMemo(() => [...(audit.data?.items ?? [])].reverse(), [audit.data]);
  const kinds = useMemo(() => Array.from(new Set(all.map((e) => e.kind))).sort(), [all]);
  const actors = useMemo(() => Array.from(new Set(all.map((e) => e.actor))).sort(), [all]);

  const filtered = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return all.filter((e) => {
      if (kindFilter && e.kind !== kindFilter) return false;
      if (actorFilter && e.actor !== actorFilter) return false;
      if (!needle) return true;
      return (
        String(e.seq).includes(needle) ||
        e.kind.toLowerCase().includes(needle) ||
        e.actor.toLowerCase().includes(needle) ||
        e.hash.toLowerCase().includes(needle) ||
        JSON.stringify(e.payload ?? "").toLowerCase().includes(needle)
      );
    });
  }, [all, kindFilter, actorFilter, search]);

  return (
    <Section
      id="audit-explorer"
      title="Hash-chained audit log explorer"
      aside={audit.data ? `${filtered.length} of ${all.length} entries` : ""}
    >
      <div class="verify">
        <button type="button" class="button" disabled={verifying} onClick={() => void runVerify()}>
          <Icon name="chain" size={18} /> Verify audit chain
        </button>
        <div role="status" data-testid="admin-audit-verify">
          {verify &&
            (verify.ok ? (
              <p>
                <Chip tone="good">Chain valid</Chip> {verify.entries} entries, head{" "}
                <code class="hash">{verify.head.slice(0, 16)}…</code>
              </p>
            ) : (
              <p>
                <Chip tone="bad">Chain broken</Chip> at entry #{verify.failed_at_seq ?? "?"}
                {verify.error ? `: ${verify.error}` : ""}
              </p>
            ))}
        </div>
      </div>

      <div class="audit-toolbar">
        <div class="audit-filters">
          <div class="field">
            <label for="audit-kind">Event kind</label>
            <select id="audit-kind" value={kindFilter} onChange={(e) => setKindFilter((e.currentTarget as HTMLSelectElement).value)}>
              <option value="">All kinds</option>
              {kinds.map((k) => (
                <option key={k} value={k}>
                  {k}
                </option>
              ))}
            </select>
          </div>
          <div class="field">
            <label for="audit-actor">Actor</label>
            <select id="audit-actor" value={actorFilter} onChange={(e) => setActorFilter((e.currentTarget as HTMLSelectElement).value)}>
              <option value="">All actors</option>
              {actors.map((a) => (
                <option key={a} value={a}>
                  {a}
                </option>
              ))}
            </select>
          </div>
          <div class="field">
            <label for="audit-search">Search payload / hash</label>
            <input
              id="audit-search"
              type="search"
              value={search}
              placeholder="Filter entries…"
              onInput={(e) => setSearch((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
        </div>
        <div class="row-actions">
          <button
            type="button"
            class="button button-small"
            data-testid="export-json"
            disabled={filtered.length === 0}
            onClick={() => downloadBlob("helvetiatel-audit-chain.json", JSON.stringify(filtered, null, 2), "application/json")}
          >
            <Icon name="download" size={14} /> Export JSON
          </button>
          <button
            type="button"
            class="button button-small"
            data-testid="export-csv"
            disabled={filtered.length === 0}
            onClick={() => downloadBlob("helvetiatel-audit-chain.csv", auditToCSV(filtered), "text/csv;charset=utf-8")}
          >
            <Icon name="download" size={14} /> Export CSV
          </button>
        </div>
      </div>

      <ErrorNote error={verifyError ?? audit.error} />

      <TableBox label="Audit log explorer table">
        <table data-testid="admin-audit">
          <caption class="visually-hidden">Tamper-evident audit journal, newest first</caption>
          <thead>
            <tr>
              <th scope="col">#</th>
              <th scope="col">Time</th>
              <th scope="col">Actor</th>
              <th scope="col">Event</th>
              <th scope="col">Previous hash</th>
              <th scope="col">Hash</th>
              <th scope="col">
                <span class="visually-hidden">Payload</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((e) => {
              const isOpen = Boolean(expanded[e.seq]);
              return (
                <>
                  <tr key={e.seq}>
                    <th scope="row">{e.seq}</th>
                    <td>{formatMoment(e.ts)}</td>
                    <td>{e.actor}</td>
                    <td>
                      <code>{e.kind}</code>
                    </td>
                    <td>
                      <code class="hash">{e.prev.slice(0, 10)}…</code>
                    </td>
                    <td>
                      <code class="hash">{e.hash.slice(0, 10)}…</code>
                    </td>
                    <td>
                      <button
                        type="button"
                        class="button button-small"
                        aria-expanded={isOpen}
                        onClick={() => setExpanded((m) => ({ ...m, [e.seq]: !m[e.seq] }))}
                      >
                        {isOpen ? "Hide" : "Payload"} <span class="visually-hidden">of entry #{e.seq}</span>
                      </button>
                    </td>
                  </tr>
                  {isOpen && (
                    <tr key={`${e.seq}-payload`} class="audit-payload-row">
                      <td colSpan={7}>
                        <pre data-testid={`audit-payload-${e.seq}`}>{JSON.stringify(e.payload, null, 2)}</pre>
                      </td>
                    </tr>
                  )}
                </>
              );
            })}
            {audit.data && filtered.length === 0 && (
              <tr>
                <td colSpan={7} class="empty">
                  No audit entries match these filters.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </TableBox>
    </Section>
  );
}
