// The navigation rail: pages in five groups, 240 px wide or 56 px of icons.
// One tab stop; the arrow keys walk the links (roving tabindex), so twenty
// links do not stand between the keyboard and the page.
import { follow } from "../nav.ts";
import { type Group, GROUPS, type Route } from "../routes.ts";

export const Icon = ({ i }: { i: string }) => (
  <svg class="i" aria-hidden="true">
    <use href={`/icons.svg#${i}`} />
  </svg>
);

const KEYS: Record<string, number> = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1, Home: -1e3, End: 1e3 };

export function Rail(props: { routes: Route[]; current: string; expanded: boolean; onToggle: () => void }) {
  const { routes, current, expanded } = props;
  const stop = routes.some((r) => r.path === current) ? current : routes[0]?.path;

  const onKeyDown = (event: KeyboardEvent) => {
    const step = KEYS[event.key];
    const links = [...(event.currentTarget as HTMLElement).querySelectorAll<HTMLElement>(".rail-link")];
    const at = links.indexOf(document.activeElement as HTMLElement);
    if (!step || at < 0) return;
    event.preventDefault();
    const to = Math.abs(step) > 1 ? (step < 0 ? 0 : links.length - 1) : (at + step + links.length) % links.length;
    links[to]?.focus();
  };

  return (
    <nav class="rail" aria-label="Pages" onKeyDown={onKeyDown}>
      <p class="rail-brand">
        <span class="rail-mark" aria-hidden="true" />
        <span class="rail-label">Hotline platform</span>
      </p>
      <div class="rail-groups">
        {(Object.keys(GROUPS) as Group[]).map((group) => {
          const items = routes.filter((r) => r.group === group);
          return (
            items.length > 0 && (
              <div key={group} class="rail-group" role="group" aria-label={GROUPS[group]} data-group={group}>
                <p class="rail-title" aria-hidden="true">
                  {GROUPS[group]}
                </p>
                {items.map((r) => (
                  <a
                    key={r.path}
                    class="rail-link"
                    href={r.path}
                    tabIndex={r.path === stop ? 0 : -1}
                    aria-current={r.path === current ? "page" : undefined}
                    onClick={(event) => follow(event, r.path)}
                  >
                    <Icon i={r.icon} />
                    <span class="rail-label">{r.label}</span>
                  </a>
                ))}
              </div>
            )
          );
        })}
      </div>
      <button
        type="button"
        class="rail-toggle"
        aria-label={`${expanded ? "Collapse" : "Expand"} navigation`}
        aria-expanded={expanded}
        aria-keyshortcuts="["
        title="Shortcut: ["
        onClick={props.onToggle}
      >
        <Icon i="rail" />
        <span class="rail-label" aria-hidden="true">
          {expanded ? "Collapse" : "Expand"}
        </span>
      </button>
    </nav>
  );
}
