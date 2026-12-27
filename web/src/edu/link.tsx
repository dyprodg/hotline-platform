// Moves between the edu pages without loading the document again. Links out
// of the suite (the wallboard) are plain links: they boot another site.
import type { ComponentChildren } from "preact";

const EVENT = "edu:navigate";

let guard: (() => boolean) | null = null;

/** Asks before leaving, e.g. with unsaved changes; null takes it back. */
export function guardLeave(ask: (() => boolean) | null): void {
  guard = ask;
}

export const mayLeave = (): boolean => !guard || guard();

export function go(href: string): void {
  if (!mayLeave()) return;
  history.pushState(null, "", href);
  window.dispatchEvent(new Event(EVENT));
}

export function onMove(listener: () => void): () => void {
  window.addEventListener(EVENT, listener);
  window.addEventListener("popstate", listener);
  return () => {
    window.removeEventListener(EVENT, listener);
    window.removeEventListener("popstate", listener);
  };
}

/** The fixed address of a lesson. */
export const wbtPath = (pack: string, wbt: string): string => `/edu/wbt/${pack}/${wbt}`;

/** The lesson of /edu/wbt/{pack}/{wbt} or /edu/wbt/{wbt}; as in static.go. */
export function wbtRoute(path: string): { pack?: string; wbt: string } | null {
  const [, first, second] = /^\/edu\/wbt\/([a-z][a-z0-9_]+)(?:\/([a-z][a-z0-9_]+))?$/.exec(path) ?? [];
  if (!first) return null;
  return second ? { pack: first, wbt: second } : { wbt: first };
}

export function Link(props: { href: string; class?: string; current?: boolean; children: ComponentChildren }) {
  return (
    <a
      href={props.href}
      class={props.class}
      aria-current={props.current ? "page" : undefined}
      onClick={(event) => {
        if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        go(props.href);
      }}
    >
      {props.children}
    </a>
  );
}
