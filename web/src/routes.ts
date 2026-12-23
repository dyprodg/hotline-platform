// The pages of the workspace. wallboard-api answers the same paths with
// index.html (`pages` in internal/app/wallboard/static.go), so a deep link
// works. Every page but the wallboard is a chunk of its own and loads on
// first visit.
import type { FunctionComponent } from "preact";

import type { Session } from "./session.ts";

export interface PageModule {
  Page: FunctionComponent;
}

/** The groups of the rail, in order. */
export const GROUPS = {
  ops: "Operations",
  plan: "Planning",
  auto: "Automation",
  customers: "Customers",
  admin: "Admin",
} as const;

export type Group = keyof typeof GROUPS;

export interface Route {
  path: string;
  label: string;
  title: string;
  group: Group;
  /** Symbol in /icons.svg. */
  icon: string;
  /** Pages that talk to the CRM show the persona selector. */
  crm?: boolean;
  /** Only administrators get this page; it stays open to them in view-as. */
  adminOnly?: boolean;
  load?: () => Promise<PageModule>;
}

export const ROUTES: readonly Route[] = [
  { path: "/", label: "Live", title: "Live wallboard", group: "ops", icon: "pulse" },
  { path: "/flow", label: "Flow", title: "Traffic flow", group: "ops", icon: "river", load: () => import("./flow/index.tsx") },
  { path: "/crm", label: "CRM", title: "Customer 360", group: "customers", icon: "person", crm: true, load: () => import("./crm/index.tsx") },
  { path: "/catalog", label: "Catalog", title: "Catalog studio", group: "customers", icon: "box", crm: true, load: () => import("./catalog/index.tsx") },
  { path: "/inbox", label: "Inbox", title: "Written inbox", group: "ops", icon: "tray", crm: true, load: () => import("./inbox/index.tsx") },
  { path: "/portal", label: "Portal", title: "My HelvetiaTel", group: "customers", icon: "globe", load: () => import("./portal/index.tsx") },
  { path: "/queues", label: "2nd Level", title: "Second-level queue", group: "customers", icon: "ladder", crm: true, load: () => import("./queues/index.tsx") },
  { path: "/agents", label: "Agents", title: "Agents and permissions", group: "admin", icon: "id", crm: true, load: () => import("./agents/index.tsx") },
  { path: "/call-lab", label: "Call Lab", title: "Call Lab", group: "auto", icon: "flask", crm: true, load: () => import("./calllab/index.tsx") },
  { path: "/wfm", label: "WFM", title: "Workforce management", group: "plan", icon: "calendar", crm: true, load: () => import("./wfm/index.tsx") },
  { path: "/workspace", label: "Desk", title: "Agent Desktop", group: "ops", icon: "headset", crm: true, load: () => import("./desk/index.tsx") },
  { path: "/voice", label: "Voice", title: "Live Voice Studio", group: "ops", icon: "wave", load: () => import("./voice/index.tsx") },
  { path: "/finops", label: "FinOps", title: "AI FinOps & Governance", group: "auto", icon: "coin", load: () => import("./finops/index.tsx") },
  { path: "/report", label: "Report", title: "Report", group: "plan", icon: "chart", load: () => import("./report/index.tsx") },
  // v4 control room (one entry per module; each page is its own chunk).
  { path: "/monitor", label: "Live Ops", title: "Live operations", group: "ops", icon: "screen", crm: true, load: () => import("./monitor/index.tsx") },
  { path: "/routing", label: "Routing", title: "Routing hub", group: "auto", icon: "fork", crm: true, load: () => import("./routing/index.tsx") },
  { path: "/flows", label: "Flows", title: "Flow Studio", group: "auto", icon: "nodes", crm: true, load: () => import("./flows/index.tsx") },
  { path: "/integrations", label: "Integrations", title: "API docking (mock only)", group: "admin", icon: "plug", crm: true, load: () => import("./integrations/index.tsx") },
  { path: "/warroom", label: "War Room", title: "War Room", group: "ops", icon: "radar", load: () => import("./warroom/index.tsx") },
  { path: "/twin", label: "Twin", title: "Twin", group: "plan", icon: "twin", load: () => import("./twin/index.tsx") },
  { path: "/adherence", label: "Adherence", title: "Real-time adherence", group: "plan", icon: "target", crm: true, load: () => import("./adherence/index.tsx") },
  {
    path: "/admin/users",
    label: "Admin",
    title: "Accounts and governance",
    group: "admin",
    icon: "shield",
    crm: true,
    adminOnly: true,
    load: () => import("./admin/index.tsx"),
  },
];

/** The route for a path; /wallboard and anything unknown is the wallboard. */
export function routeFor(pathname: string): Route {
  const clean = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  return ROUTES.find((route) => route.path === clean) ?? (ROUTES[0] as Route);
}

/**
 * Whether the role the session acts in may open a page. wallboard-api names
 * the pages (allowed_routes); without that list, on a stack without login,
 * every page is open.
 */
export function allowed(route: Route, session: Session | null): boolean {
  return !session?.allowedRoutes || session.allowedRoutes.includes(route.path);
}

/** The pages of the navigation for a session. */
export const routesFor = (session: Session | null): Route[] => ROUTES.filter((route) => allowed(route, session));
