import type { FunctionComponent } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import { follow, onNavigate } from "./nav.ts";
import { PersonaBar } from "./persona.tsx";
import { allowed, type Route, routeFor, routesFor } from "./routes.ts";
import { loadSession, onViewAs, PLATFORM_ROLE_LABELS, type Session, setViewAs, signOut } from "./session.ts";
import { Wallboard } from "./wallboard/view.tsx";

// Loaded page modules, kept for the whole visit.
const loaded = new Map<string, FunctionComponent>();

type PaletteModule = typeof import("./cmdk.tsx");

function useLocation() {
  const read = () => ({ path: routeFor(location.pathname).path, search: location.search });
  const [where, setWhere] = useState(read);
  useEffect(() => {
    const update = () => setWhere(read());
    window.addEventListener("popstate", update);
    const off = onNavigate(update);
    return () => {
      window.removeEventListener("popstate", update);
      off();
    };
  }, []);
  return where;
}

export function App() {
  const { path, search } = useLocation();
  const route = routeFor(path);
  const main = useRef<HTMLElement>(null);
  const first = useRef(true);
  const [session, setSession] = useState<Session | null>(null);
  // The quick switcher is a chunk of its own, fetched on first use.
  const [palette, setPalette] = useState<PaletteModule | null>(null);
  const [switching, setSwitching] = useState(false);

  useEffect(() => {
    const load = () => void loadSession().then(setSession);
    load();
    return onViewAs(load);
  }, []);

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.altKey || event.key.toLowerCase() !== "k") return;
      event.preventDefault();
      setSwitching((on) => !on);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  useEffect(() => {
    if (switching && !palette) void import("./cmdk.tsx").then(setPalette, () => setSwitching(false));
  }, [switching, palette]);

  useEffect(() => {
    document.title = `${route.title} · Hotline platform`;
    // After a change of page the focus moves on, as with a full page load.
    if (!first.current) main.current?.focus();
    first.current = false;
  }, [route]);

  const routes = routesFor(session);
  const admin = session?.role === "admin";
  const viewAs = admin && session.effectiveRole !== "admin" ? session.effectiveRole : undefined;
  // The accounts page stays open to an administrator in view-as: it holds the switch back.
  const waitingSession = session === null && route.adminOnly === true;
  const open = !waitingSession && (allowed(route, session) || (admin && route.adminOnly === true));

  return (
    <>
      <a class="skip" href="#main">
        Skip to content
      </a>
      <header class="site-head">
        <p class="brand">Hotline platform</p>
        <nav aria-label="Pages">
          {routes.map((r) => (
            <a
              key={r.path}
              href={r.path}
              aria-current={r.path === route.path ? "page" : undefined}
              onClick={(event) => follow(event, r.path)}
            >
              {r.label}
            </a>
          ))}
          <button
            type="button"
            class="nav-key"
            title="Quick switcher: jump to a page or a customer"
            aria-keyshortcuts="Meta+K Control+K"
            onClick={() => setSwitching(true)}
          >
            <span class="visually-hidden">Quick switcher </span>⌘K
          </button>
          {viewAs ? (
            <button type="button" class="role-badge" data-testid="role-badge" title="Back to your own role" onClick={() => setViewAs("")}>
              View as {PLATFORM_ROLE_LABELS[viewAs]} <span aria-hidden="true">×</span>
              <span class="visually-hidden">, reset</span>
            </button>
          ) : (
            session?.role &&
            (admin ? (
              <a class="role-badge" data-testid="role-badge" href="/admin/users" onClick={(event) => follow(event, "/admin/users")}>
                Role · {PLATFORM_ROLE_LABELS[session.role]}
              </a>
            ) : (
              <span class="role-badge" data-testid="role-badge">
                Role · {PLATFORM_ROLE_LABELS[session.role]}
              </span>
            ))
          )}
          {session?.auth && (
            <button type="button" class="sign-out" onClick={() => void signOut()} title={`Signed in as ${session.user}`}>
              Sign out
            </button>
          )}
        </nav>
        {route.crm && <PersonaBar />}
      </header>
      <main id="main" ref={main} tabIndex={-1}>
        <Page key={route.path + search} route={route} blocked={!open && !waitingSession} waiting={waitingSession} />
      </main>
      <footer class="site-foot">
        <p>All data is synthetic. HelvetiaTel AG does not exist.</p>
        <p>
          <a href="https://github.com/dyprodg/hotline-platform">Source code</a>
        </p>
      </footer>
      {switching && palette && <palette.Palette routes={routes} onClose={() => setSwitching(false)} />}
    </>
  );
}

function Page({ route, blocked, waiting }: { route: Route; blocked: boolean; waiting: boolean }) {
  const [, rerender] = useState(0);
  const [failed, setFailed] = useState(false);
  const Loaded = route.load ? loaded.get(route.path) : Wallboard;

  useEffect(() => {
    if (blocked || waiting || Loaded || !route.load) return;
    let live = true;
    route.load().then(
      (module) => {
        loaded.set(route.path, module.Page);
        if (live) rerender((n) => n + 1);
      },
      () => live && setFailed(true),
    );
    return () => {
      live = false;
    };
  }, [route, Loaded, blocked, waiting]);

  if (Loaded && !blocked && !waiting) return <Loaded />;
  return (
    <header class="page-head">
      <h1 tabIndex={-1}>{route.title}</h1>
      <p class="page-note" role="status" data-testid={blocked ? "page-blocked" : undefined}>
        {blocked
          ? "This page is not part of the role you act in."
          : failed
            ? "This page could not be loaded. Check the connection and reload."
            : "Loading…"}
      </p>
    </header>
  );
}
