// "What AI deflection buys you": Erlang C on the running quarter hour.
import { useState } from "preact/hooks";

import { formatCount, formatDuration, formatPercent } from "../format.ts";
import { Section } from "../ui.tsx";
import { currentLoad, project, TARGET_LEVEL, TARGET_SECONDS } from "./erlang.ts";
import type { Snapshot } from "./snapshot.ts";

const seconds = (s: number) => (Number.isFinite(s) ? formatDuration(s * 1000) : "overloaded");
const agents = (n: number) => (n < 0 ? "–" : formatCount(n));

export function Deflection({ snapshot }: { snapshot: Snapshot | null }) {
  const [share, setShare] = useState(30);
  const load = snapshot && currentLoad(snapshot);
  const now = load && project(load, 0);
  const ai = load && project(load, share / 100);
  const saved = now && ai && now.required >= 0 && ai.required >= 0 ? now.required - ai.required : null;
  return (
    <Section
      id="deflection"
      cls="wb-defl"
      title="What AI deflection buys you"
      aside={`Erlang C, target ${formatPercent(TARGET_LEVEL)} in ${TARGET_SECONDS}s`}
    >
      <div class="deflection">
        <div class="deflection-control">
          <label for="deflection-share">
            Contacts the level-1 voice AI resolves: <strong data-testid="deflection-share">{share}%</strong>
          </label>
          <input
            id="deflection-share"
            type="range"
            min={0}
            max={60}
            step={5}
            value={share}
            aria-valuetext={`${share} percent`}
            onInput={(event) => setShare(Number((event.currentTarget as HTMLInputElement).value))}
          />
          <p class="deflection-note">
            {load
              ? `Load now: ${formatCount(Math.round(load.perHour))} contacts per hour, handle time ${formatDuration(load.ahtSec * 1000)}, ${formatCount(load.agents)} agents staffed.`
              : "Waiting for contacts in this quarter hour."}
          </p>
        </div>
        <table class="deflection-table">
          <caption class="visually-hidden">Projection without and with AI deflection</caption>
          <thead>
            <tr>
              <td />
              <th scope="col">Now</th>
              <th scope="col">With {share}% AI</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <th scope="row">Service level</th>
              <td>{formatPercent(now?.serviceLevel)}</td>
              <td data-testid="deflection-level">{formatPercent(ai?.serviceLevel)}</td>
            </tr>
            <tr>
              <th scope="row">Speed of answer</th>
              <td>{now ? seconds(now.asaSec) : "–"}</td>
              <td data-testid="deflection-asa">{ai ? seconds(ai.asaSec) : "–"}</td>
            </tr>
            <tr>
              <th scope="row">Agents needed</th>
              <td>{now ? agents(now.required) : "–"}</td>
              <td>{ai ? agents(ai.required) : "–"}</td>
            </tr>
            <tr class="deflection-saved">
              <th scope="row">Agents freed</th>
              <td />
              <td data-testid="deflection-saved">{saved == null ? "–" : formatCount(saved)}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </Section>
  );
}
