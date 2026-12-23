import type { FunctionComponent } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

import { onNavigate } from "./nav.ts";
import { allowed, ROUTES, type Route, routeFor, routesFor } from "./routes.ts";
import { loadSession, onViewAs, type Session } from "./session.ts";
import { Rail } from "./shell/rail.tsx";
import { applyTheme, kioskAsked, railStored, remember, typing } from "./shell/theme.ts";
import { Topbar } from "./shell/topbar.tsx";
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
  const [expanded, setExpanded] = useState(() => (railStored() ?? (innerWidth >= 1200 ? "expanded" : "")) === "expanded");
  const [kiosk, setKiosk] = useState(kioskAsked);

  const toggleRail = () => {
    remember("hp.rail", expanded ? "collapsed" : "expanded");
    setExpanded(!expanded);
  };
  // Wall screen mode: fullscreen where the browser allows it, the layout in any case.
  const toggleKiosk = () => {
    if (!kiosk) document.documentElement.requestFullscreen?.().catch(() => {});
    else if (document.fullscreenElement) void document.exitFullscreen();
    setKiosk(!kiosk);
  };

  useEffect(() => applyTheme(kiosk), [kiosk]);

  useEffect(() => {
    // Leaving fullscreen (Esc) leaves the mode too.
    const onFullscreen = () => !document.fullscreenElement && setKiosk(false);
    const onKey = (event: KeyboardEvent) => {
      if (typing(event) || switching) return;
      if (event.key === "[") toggleRail();
      else if (event.key === "f" || event.key === "F") toggleKiosk();
      else if (event.key === "Escape" && kiosk) setKiosk(false);
    };
    document.addEventListener("fullscreenchange", onFullscreen);
    window.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("fullscreenchange", onFullscreen);
      window.removeEventListener("keydown", onKey);
    };
  });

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
    main.current?.scrollTo?.(0, 0);
    first.current = false;
  }, [route]);

  const routes = routesFor(session);
  const admin = session?.role === "admin";
  // The accounts page stays open to an administrator in view-as: it holds the switch back.
  const waitingSession = session === null && route.adminOnly === true;
  const open = !waitingSession && (allowed(route, session) || (admin && route.adminOnly === true));

  return (
    <div class="app" data-rail={expanded ? "expanded" : "collapsed"} data-kiosk={kiosk ? "" : undefined}>
      <a class="skip" href="#main">
        Skip to content
      </a>
      <Rail routes={routes} current={route.path} expanded={expanded} onToggle={toggleRail} />
      <Topbar
        route={route}
        session={session}
        monitor={allowed(ROUTES[0] as Route, session)}
        kiosk={kiosk}
        onKiosk={toggleKiosk}
        onSwitch={() => setSwitching(true)}
      />
      <main id="main" class="app-main" ref={main} tabIndex={-1}>
        <div class="canvas">
          <Page key={route.path + search} route={route} blocked={!open && !waitingSession} waiting={waitingSession} />
        </div>
      </main>
      {/* A row of the shell, not of the scroller: page height never moves it. */}
      <footer class="canvas-foot">
        <p>All data is synthetic. HelvetiaTel AG does not exist.</p>
        <a href="https://github.com/dyprodg/hotline-platform">Source code</a>
      </footer>
      {switching && palette && <palette.Palette routes={routes} onClose={() => setSwitching(false)} />}
    </div>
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
