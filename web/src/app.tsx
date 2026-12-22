import type { FunctionComponent } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import { follow, onNavigate } from "./nav.ts";
import { PersonaBar } from "./persona.tsx";
import { type Route, ROUTES, routeFor } from "./routes.ts";
import { loadSession, signOut } from "./session.ts";
import { Wallboard } from "./wallboard/view.tsx";

// Loaded page modules, kept for the whole visit.
const loaded = new Map<string, FunctionComponent>();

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
  const [user, setUser] = useState<string | null>(null);

  useEffect(() => {
    void loadSession().then((session) => setUser(session?.auth ? session.user : null));
  }, []);

  useEffect(() => {
    document.title = `${route.title} · Hotline platform`;
    // After a change of page the focus moves on, as with a full page load.
    if (!first.current) main.current?.focus();
    first.current = false;
  }, [route]);

  return (
    <>
      <a class="skip" href="#main">
        Skip to content
      </a>
      <header class="site-head">
        <p class="brand">Hotline platform</p>
        <nav aria-label="Pages">
          {ROUTES.map((r) => (
            <a
              key={r.path}
              href={r.path}
              aria-current={r.path === route.path ? "page" : undefined}
              onClick={(event) => follow(event, r.path)}
            >
              {r.label}
            </a>
          ))}
          {user && (
            <button type="button" class="sign-out" onClick={() => void signOut()} title={`Signed in as ${user}`}>
              Sign out
            </button>
          )}
        </nav>
        {route.crm && <PersonaBar />}
      </header>
      <main id="main" ref={main} tabIndex={-1}>
        <Page key={route.path + search} route={route} />
      </main>
      <footer class="site-foot">
        <p>All data is synthetic. HelvetiaTel AG does not exist.</p>
        <p>
          <a href="https://github.com/dyprodg/hotline-platform">Source code</a>
        </p>
      </footer>
    </>
  );
}

function Page({ route }: { route: Route }) {
  const [, rerender] = useState(0);
  const [failed, setFailed] = useState(false);
  const Loaded = route.load ? loaded.get(route.path) : Wallboard;

  useEffect(() => {
    if (Loaded || !route.load) return;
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
  }, [route, Loaded]);

  if (Loaded) return <Loaded />;
  return (
    <header class="page-head">
      <h1 tabIndex={-1}>{route.title}</h1>
      <p class="page-note" role="status">
        {failed ? "This page could not be loaded. Check the connection and reload." : "Loading…"}
      </p>
    </header>
  );
}
