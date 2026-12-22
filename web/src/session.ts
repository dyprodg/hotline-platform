// The login lives in wallboard-api (internal/app/wallboard/auth.go). When it
// is on, an expired session answers 401 and the page sends the browser to the
// login, which brings it back afterwards. When it is off, nothing changes.
//
// A signed-in account has a platform role (internal/telco/api/types.go). It
// decides which pages the navigation shows and which administrative routes
// crm-service accepts. An administrator may look at the dashboard as another
// role: the choice travels as X-Hotline-View-As, and wallboard-api ignores it
// for everybody else.

/** PlatformRoles, least privileged first. */
export const PLATFORM_ROLES = ["agent_l1", "agent_l2", "wfm_planner", "product_manager", "supervisor", "admin"] as const;
export type PlatformRole = (typeof PLATFORM_ROLES)[number];

export const PLATFORM_ROLE_LABELS: Record<PlatformRole, string> = {
  agent_l1: "Agent L1",
  agent_l2: "Agent L2",
  wfm_planner: "WFM planner",
  product_manager: "Product manager",
  supervisor: "Supervisor",
  admin: "Admin",
};

const isRole = (value: unknown): value is PlatformRole => PLATFORM_ROLES.includes(value as PlatformRole);

export interface Session {
  /** Whether a login is in use at all. */
  auth: boolean;
  user?: string;
  displayName?: string;
  /** The role of the account, and the role it acts in (view-as). */
  role?: PlatformRole;
  effectiveRole?: PlatformRole;
  /** The pages the effective role may open; absent means every page. */
  allowedRoutes?: string[];
}

export const VIEW_AS_HEADER = "X-Hotline-View-As";
const VIEW_AS_KEY = "hotline.viewAs";

/** The role an administrator looks at the dashboard as; "" for their own. */
export function getViewAs(): PlatformRole | "" {
  try {
    const value = sessionStorage.getItem(VIEW_AS_KEY);
    return isRole(value) ? value : "";
  } catch {
    return "";
  }
}

const listeners = new Set<() => void>();

/** Called after the view-as role changed, so the session can be asked again. */
export function onViewAs(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function setViewAs(role: PlatformRole | ""): void {
  try {
    if (isRole(role)) sessionStorage.setItem(VIEW_AS_KEY, role);
    else sessionStorage.removeItem(VIEW_AS_KEY);
  } catch {
    // Private mode without storage: nothing to keep.
  }
  for (const listener of listeners) listener();
}

/** Adds X-Hotline-View-As to the headers of a request when a role is picked. */
export function withViewAs(headers: Record<string, string>): Record<string, string> {
  const role = getViewAs();
  if (role) headers[VIEW_AS_HEADER] = role;
  return headers;
}

let current: Session | null = null;
const sessionListeners = new Set<(session: Session | null) => void>();

/** The answer of the last loadSession. */
export const currentSession = (): Session | null => current;

/** Called with every new answer of loadSession. */
export function onSession(listener: (session: Session | null) => void): () => void {
  sessionListeners.add(listener);
  return () => sessionListeners.delete(listener);
}

/** Asks who is signed in; null when the service cannot tell right now. */
export async function loadSession(): Promise<Session | null> {
  try {
    const response = await fetch("/api/v1/session", { cache: "no-store", headers: withViewAs({}) });
    if (!response.ok) return null;
    const body = (await response.json()) as Record<string, unknown> | null;
    if (typeof body !== "object" || body === null || !("auth" in body)) return null;
    // A login without a user is no session: the page then shows no account.
    const session: Session = { auth: body["auth"] === true && typeof body["user"] === "string" };
    if (typeof body["user"] === "string") session.user = body["user"];
    if (typeof body["display_name"] === "string") session.displayName = body["display_name"];
    if (isRole(body["role"])) session.role = body["role"];
    if (isRole(body["effective_role"])) session.effectiveRole = body["effective_role"];
    const routes = body["allowed_routes"];
    if (Array.isArray(routes)) session.allowedRoutes = routes.filter((r): r is string => typeof r === "string");
    current = session;
    for (const listener of sessionListeners) listener(session);
    return session;
  } catch {
    return null;
  }
}

/** Goes to the login page and back to this page afterwards. */
export function toLogin(): void {
  location.assign(`/login?next=${encodeURIComponent(location.pathname + location.search)}`);
}

/** Ends the session on the server, which also clears the cookie. */
export async function signOut(): Promise<void> {
  try {
    setViewAs("");
    await fetch("/api/v1/logout", { method: "POST", headers: { Accept: "application/json" } });
  } finally {
    location.assign("/login");
  }
}
