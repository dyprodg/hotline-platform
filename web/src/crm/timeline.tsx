// Unified Customer 360 Timeline: chronological audit, verification,
// diagnostics, contract lifecycle, billing and L2 decisions.
import { useState } from "preact/hooks";

import { crm } from "../api/crm.ts";
import { formatMoment } from "../format.ts";
import { Section } from "../ui.tsx";
import { ErrorNote, useLoad } from "../workspace/ui.tsx";

export function TimelineSection({ customerId, refreshKey }: { customerId: string; refreshKey: number }) {
  const [order, setOrder] = useState<"desc" | "asc">("desc");
  const [kindFilter, setKindFilter] = useState("");
  const loaded = useLoad((signal) => crm.timeline(customerId, order, { signal }), [customerId, order, refreshKey]);
  const all = loaded.data?.items ?? [];
  const kinds = Array.from(new Set(all.map((e) => e.kind))).sort();
  const visible = kindFilter ? all.filter((e) => e.kind === kindFilter) : all;

  return (
    <Section id="timeline" title="Customer 360 timeline" aside={loaded.data ? `${visible.length} of ${all.length} events` : ""}>
      <div class="timeline-controls">
        <div class="field">
          <label for="timeline-order">Sort order</label>
          <select id="timeline-order" value={order} onChange={(e) => setOrder((e.currentTarget as HTMLSelectElement).value as "desc" | "asc")}>
            <option value="desc">Newest first</option>
            <option value="asc">Oldest first</option>
          </select>
        </div>
        <div class="field">
          <label for="timeline-kind">Event kind</label>
          <select id="timeline-kind" value={kindFilter} onChange={(e) => setKindFilter((e.currentTarget as HTMLSelectElement).value)}>
            <option value="">All events</option>
            {kinds.map((k) => (
              <option key={k} value={k}>
                {k}
              </option>
            ))}
          </select>
        </div>
      </div>
      <ErrorNote error={loaded.error} />
      <ol class="timeline" data-testid="customer-timeline">
        {visible.map((ev, idx) => (
          <li key={`${ev.seq}-${ev.ts}-${idx}`} class={ev.seq > 0 ? "timeline-item timeline-item-recent" : "timeline-item"}>
            <div class="timeline-head">
              <span>{formatMoment(ev.ts)}</span>
              <code>{ev.kind}</code>
              <span>by {ev.actor}</span>
              {ev.via && <span>via {ev.via}</span>}
              <span>{ev.seq > 0 ? `#${ev.seq}` : "seed"}</span>
            </div>
            <p class="timeline-summary">{ev.summary}</p>
          </li>
        ))}
        {loaded.data && visible.length === 0 && <li class="empty">No timeline events match this filter.</li>}
      </ol>
    </Section>
  );
}
