// The pages of the workspace. wallboard-api answers the same paths with
// index.html (`pages` in internal/app/wallboard/static.go), so a deep link
// works. Every page but the wallboard is a chunk of its own and loads on
// first visit.
import type { FunctionComponent } from "preact";

export interface PageModule {
  Page: FunctionComponent;
}

export interface Route {
  path: string;
  label: string;
  title: string;
  /** Pages that talk to the CRM show the persona selector. */
  crm?: boolean;
  load?: () => Promise<PageModule>;
}

export const ROUTES: readonly Route[] = [
  { path: "/", label: "Live", title: "Live wallboard" },
  { path: "/flow", label: "Flow", title: "Traffic flow", load: () => import("./flow/index.tsx") },
  { path: "/crm", label: "CRM", title: "Customer 360", crm: true, load: () => import("./crm/index.tsx") },
  { path: "/queues", label: "2nd Level", title: "Second-level queue", crm: true, load: () => import("./queues/index.tsx") },
  { path: "/agents", label: "Agents", title: "Agents and permissions", crm: true, load: () => import("./agents/index.tsx") },
  { path: "/call-lab", label: "Call Lab", title: "Call Lab", crm: true, load: () => import("./calllab/index.tsx") },
  { path: "/report", label: "Report", title: "Report", load: () => import("./report/index.tsx") },
];

/** The route for a path; /wallboard and anything unknown is the wallboard. */
export function routeFor(pathname: string): Route {
  const clean = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  return ROUTES.find((route) => route.path === clean) ?? (ROUTES[0] as Route);
}
