// The routing tree: channels -> Ring-Routing queues -> sites -> agents, as
// SVG. Geometry lives in attributes and state in classes only (strict CSP).
// Particles are SVG animateMotion on busy edges; none under reduced motion.
import { useEffect, useRef } from "preact/hooks";

import type { MonState } from "./state.ts";
import { channelOf, siteOf } from "./state.ts";

const W = 960;
const ROW = 22;
const X = { ch: 70, q: 310, site: 570, agent: 800 };
const CHANNELS = ["voice", "chat", "mail"] as const;

const curve = (x1: number, y1: number, x2: number, y2: number) => {
  const mx = (x1 + x2) / 2;
  return `M${x1},${y1} C${mx},${y1} ${mx},${y2} ${x2},${y2}`;
};

const spread = (n: number, height: number, i: number) => ((i + 1) * height) / (n + 1);

interface Edge {
  key: string;
  d: string;
  busy: boolean;
}

export function RoutingTree({ state, motion, onAgent }: { state: MonState; motion: boolean; onAgent?: (id: string) => void }) {
  const svg = useRef<SVGSVGElement>(null);
  useEffect(() => {
    const onVis = () => {
      const el = svg.current;
      if (!el || typeof el.pauseAnimations !== "function") return;
      if (document.hidden) el.pauseAnimations();
      else el.unpauseAnimations();
    };
    document.addEventListener("visibilitychange", onVis);
    return () => document.removeEventListener("visibilitychange", onVis);
  }, []);

  const agents = Object.values(state.agents).sort((a, b) => siteOf(a.id, state.agentSites).localeCompare(siteOf(b.id, state.agentSites)) || a.id.localeCompare(b.id));
  const queues = Object.values(state.queues).sort((a, b) => a.vq.localeCompare(b.vq));
  const siteIds = [...state.sites.map((s) => s.id), "ai"];
  const H = Math.max(360, agents.length * ROW + 40);

  const yCh = (c: string) => spread(CHANNELS.length, H, CHANNELS.indexOf(c as (typeof CHANNELS)[number]));
  const yQ = new Map(queues.map((q, i) => [q.vq, spread(queues.length, H, i)]));
  const ySite = new Map(siteIds.map((s, i) => [s, spread(siteIds.length, H, i)]));
  const yAgent = new Map(agents.map((a, i) => [a.id, 20 + i * ROW + ROW / 2]));

  const edges: Edge[] = [];
  for (const q of queues) {
    const y = yQ.get(q.vq) ?? 0;
    edges.push({ key: `c-${q.vq}`, d: curve(X.ch + 40, yCh(channelOf(q.vq)), X.q - 70, y), busy: q.waiting > 0 });
    const linked = new Set<string>();
    for (const a of agents) if (a.queues.includes(q.vq)) linked.add(siteOf(a.id, state.agentSites));
    for (const s of linked) {
      const busy = agents.some((a) => siteOf(a.id, state.agentSites) === s && a.queues.includes(q.vq) && a.routing === "INTERACTING");
      edges.push({ key: `q-${q.vq}-${s}`, d: curve(X.q + 70, y, X.site - 50, ySite.get(s) ?? 0), busy });
    }
  }
  for (const a of agents) {
    const s = siteOf(a.id, state.agentSites);
    edges.push({
      key: `s-${a.id}`,
      d: curve(X.site + 50, ySite.get(s) ?? 0, X.agent - 8, yAgent.get(a.id) ?? 0),
      busy: a.routing === "INTERACTING" || a.routing === "ALERTING",
    });
  }

  const siteName = new Map(state.sites.map((s) => [s.id, s]));
  return (
    <svg
      ref={svg}
      class="mon-tree"
      viewBox={`0 0 ${W} ${H}`}
      width="100%"
      height={H}
      role="img"
      aria-label={`Routing tree: ${queues.length} queues, ${state.sites.length} sites, ${agents.length} agents`}
    >
      {edges.map((e) => (
        <g key={e.key}>
          <path id={`mon-e-${e.key}`} class={e.busy ? "mon-edge mon-edge-busy" : "mon-edge"} d={e.d} />
          {motion && e.busy && (
            <circle class="mon-particle" r="3">
              <animateMotion dur="1.8s" repeatCount="indefinite">
                <mpath href={`#mon-e-${e.key}`} />
              </animateMotion>
            </circle>
          )}
        </g>
      ))}
      {CHANNELS.map((c) => (
        <g key={c} transform={`translate(${X.ch},${yCh(c)})`}>
          <rect class="mon-node mon-node-ch" x={-40} y={-14} width={80} height={28} rx={6} />
          <text class="mon-label" text-anchor="middle" y={4}>
            {c}
          </text>
        </g>
      ))}
      {queues.map((q) => {
        const heat = q.heat >= 0.7 ? "hot" : q.heat >= 0.35 ? "warm" : "cool";
        return (
          <g key={q.vq} transform={`translate(${X.q},${yQ.get(q.vq) ?? 0})`}>
            <rect
              class={`mon-node mon-q mon-heat-${heat}${q.emergency ? " mon-emergency" : ""}`}
              x={-70}
              y={-16}
              width={140}
              height={32}
              rx={6}
            />
            <text class="mon-label mon-small" text-anchor="middle" y={-3}>
              {q.vq.replace(/^VQ_/, "")}
            </text>
            <text class="mon-label mon-small" text-anchor="middle" y={11}>
              {`${q.waiting} waiting · SL ${Math.round(q.sl_pct)}%`}
            </text>
          </g>
        );
      })}
      {siteIds.map((s) => {
        const site = siteName.get(s);
        const down = site ? !site.up : false;
        return (
          <g key={s} transform={`translate(${X.site},${ySite.get(s) ?? 0})`}>
            <rect class={down ? "mon-node mon-site mon-down" : "mon-node mon-site"} x={-50} y={-14} width={100} height={28} rx={14} />
            <text class="mon-label mon-small" text-anchor="middle" y={4}>
              {site ? `${site.canton}${down ? " ✕ down" : ""}` : "AI pool"}
            </text>
          </g>
        );
      })}
      {agents.map((a) => (
        <g key={a.id} transform={`translate(${X.agent},${yAgent.get(a.id) ?? 0})`}>
          <circle class={`mon-ring mon-r-${a.routing.toLowerCase()}`} r={7} onClick={() => onAgent?.(a.id)} />
          <text class="mon-label mon-small" x={14} y={4}>
            {`${a.name} · ${a.routing.toLowerCase().replace("_", " ")}`}
          </text>
        </g>
      ))}
    </svg>
  );
}
