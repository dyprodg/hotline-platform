import { useEffect, useRef, useState } from "preact/hooks";

import { Report } from "./report/index.tsx";
import { loadSession, signOut } from "./session.ts";
import { Wallboard } from "./wallboard/view.tsx";

const PAGES = [
  { path: "/", label: "Live", title: "Live wallboard" },
  { path: "/report", label: "Report", title: "Report" },
] as const;

type Path = (typeof PAGES)[number]["path"];

// wallboard-api answers the same paths, see `pages` in static.go.
const toPath = (pathname: string): Path => (pathname === "/report" ? "/report" : "/");

export function App() {
  const [path, setPath] = useState<Path>(() => toPath(location.pathname));
  const main = useRef<HTMLElement>(null);
  const moved = useRef(false);
  const [user, setUser] = useState<string | null>(null);

  useEffect(() => {
    void loadSession().then((session) => setUser(session?.auth ? session.user : null));
  }, []);

  useEffect(() => {
    const onPopState = () => {
      moved.current = true;
      setPath(toPath(location.pathname));
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  useEffect(() => {
    document.title = `${PAGES.find((page) => page.path === path)?.title} · Hotline platform`;
    // After a change of page the focus moves on, as with a full page load.
    if (moved.current) main.current?.focus();
  }, [path]);

  const go = (event: MouseEvent, next: Path) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    if (next === path) return;
    history.pushState(null, "", next);
    moved.current = true;
    setPath(next);
    window.scrollTo(0, 0);
  };

  return (
    <>
      <a class="skip" href="#main">
        Skip to content
      </a>
      <header class="site-head">
        <p class="brand">Hotline platform</p>
        <nav aria-label="Pages">
          {PAGES.map((page) => (
            <a
              key={page.path}
              href={page.path}
              aria-current={page.path === path ? "page" : undefined}
              onClick={(event) => go(event, page.path)}
            >
              {page.label}
            </a>
          ))}
          {user && (
            <button type="button" class="sign-out" onClick={() => void signOut()} title={`Signed in as ${user}`}>
              Sign out
            </button>
          )}
        </nav>
      </header>
      <main id="main" ref={main} tabIndex={-1}>
        {path === "/report" ? <Report /> : <Wallboard />}
      </main>
      <footer class="site-foot">
        <p>All data is synthetic. Musterwerk Energie AG does not exist.</p>
        <p>
          <a href="https://github.com/dyprodg/hotline-platform">Source code</a>
        </p>
      </footer>
    </>
  );
}

