// The agent edu suite: hub, workspace, practice desk, quests, transcripts,
// suitability board and authoring studio under one navigation bar. Its own site next to the control room (boot.tsx).
import type { FunctionComponent } from "preact";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";

import { loadSession } from "../session.ts";
import { eduApi, type Lang, LANGS, learnerId, type Pack, type PackInfo, type Progress, recall, remember, tx } from "./api.ts";
import { BoardPage } from "./board.tsx";
import { Desk } from "./desk.tsx";
import { quizGuard, useQuizLock } from "./guard.ts";
import { Hub } from "./hub.tsx";
import { go, Link, mayLeave, onMove, wbtRoute } from "./link.tsx";
import { Quests } from "./quests.tsx";
import { Studio } from "./studio.tsx";
import { Transcripts } from "./transcripts.tsx";
import { type Ctx, Failure, messageOf, QuizLocked } from "./ui.tsx";
import { Wbt } from "./wbt.tsx";
import { WorkspacePage } from "./workspace.tsx";
import "./edu.css";

interface Route {
  path: string;
  label: string;
  Page: FunctionComponent<Ctx>;
  /** Shows learning material, so it closes while a quiz runs elsewhere. */
  material?: boolean;
}

const PAGES: Route[] = [
  { path: "/edu", label: "Hub", Page: Hub },
  { path: "/edu/workspace", label: "Workspace", Page: WorkspacePage },
  { path: "/edu/desk", label: "Desk", Page: Desk },
  { path: "/edu/quests", label: "Quests", Page: Quests, material: true },
  { path: "/edu/transcripts", label: "Transcripts", Page: Transcripts, material: true },
  { path: "/edu/board", label: "Board", Page: BoardPage },
  { path: "/edu/studio", label: "Studio", Page: Studio, material: true },
];
/** The permalinks of the lessons; not in the navigation. */
const LESSON: Route = { path: "/edu/wbt", label: "Lesson", Page: Wbt, material: true };

/** The page of a path; anything unknown is the hub. */
export const pageFor = (path: string): Route => (wbtRoute(path) && LESSON) || (PAGES.find((p) => p.path === path.replace(/\/+$/, "")) ?? PAGES[0]!);

// The roles crm-service lets write packs (rolesEduAuthor in mod_edu.go).
const AUTHORS = ["product_manager", "supervisor", "admin"];
// The roles that see the team on the board (rolesEduLead).
const LEADS = ["supervisor", "admin"];

/** The pack a permalink asks for; null leaves the choice to the caller. */
async function packOfLesson(list: PackInfo[], last: string): Promise<string | null> {
  const route = wbtRoute(location.pathname);
  if (!route) return null;
  if (route.pack) return list.some((p) => p.id === route.pack) ? route.pack : null;
  if (list.length < 2) return null;
  // The short form names no pack: the last one used goes first.
  for (const id of [last, ...list.map((p) => p.id).filter((p) => p !== last)]) {
    if ((await eduApi.pack(id)).wbt_modules.some((m) => m.id === route.wbt)) return id;
  }
  return null;
}

export function Page() {
  const [path, setPath] = useState(location.pathname);
  const page = pageFor(path);
  const [packs, setPacks] = useState<PackInfo[] | null>(null);
  const [pack, setPack] = useState<Pack | null>(null);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [chosen, setChosen] = useState<string>(() => recall("edu.lang"));
  const [author, setAuthor] = useState(true);
  const [lead, setLead] = useState<boolean | null>(null);
  const closed = useQuizLock() && page.material === true;
  const [error, setError] = useState("");
  const main = useRef<HTMLElement>(null);
  const moved = useRef(false);
  const learner = learnerId();

  useEffect(
    () =>
      onMove(() => {
        moved.current = true;
        setPath(location.pathname);
      }),
    [],
  );
  useEffect(() => {
    quizGuard().open();
    return () => quizGuard().close();
  }, []);
  useEffect(() => {
    document.title = `${page.label} · Agent Edu Suite`;
    if (moved.current) {
      main.current?.focus();
      window.scrollTo?.(0, 0);
    }
  }, [path]);

  const wanted = useRef("");
  const refresh = useCallback(async () => {
    const id = wanted.current;
    try {
      const p = await eduApi.progress(learner, id);
      if (wanted.current === id) setProgress(p);
    } catch (err) {
      setError(messageOf(err));
    }
  }, [learner]);

  const open = useCallback(
    async (id: string) => {
      wanted.current = id;
      setError("");
      try {
        const [p] = await Promise.all([eduApi.pack(id), refresh()]);
        if (wanted.current !== id) return;
        remember("edu.pack", id);
        setPack(p);
      } catch (err) {
        setError(messageOf(err));
      }
    },
    [refresh],
  );

  /** Reads the list of packs and opens the last one used, else the first. */
  const load = useCallback(async () => {
    setError("");
    try {
      const list = await eduApi.packs();
      setPacks(list);
      const last = (list.find((p) => p.id === recall("edu.pack")) ?? list[0])?.id;
      const id = last && ((await packOfLesson(list, last)) ?? last);
      if (id) await open(id);
      else setPack(null);
    } catch (err) {
      setError(messageOf(err));
    }
  }, [open]);

  useEffect(() => {
    void load();
    // Without a login every visitor acts as an administrator.
    void loadSession().then((s) => {
      setAuthor(!s?.effectiveRole || AUTHORS.includes(s.effectiveRole));
      setLead(!s?.effectiveRole || LEADS.includes(s.effectiveRole));
    });
  }, [load]);

  // A permalink may lead to a lesson of another pack.
  useEffect(() => {
    const asked = wbtRoute(path)?.pack;
    if (asked && wanted.current && asked !== wanted.current && packs?.some((p) => p.id === asked)) void open(asked);
  }, [path]);

  const saved = (p: Pack) => {
    wanted.current = p.id;
    remember("edu.pack", p.id);
    setPack(p);
    void refresh();
    eduApi.packs().then(setPacks, (err: unknown) => setError(messageOf(err)));
  };

  const languages = pack?.languages ?? LANGS;
  const lang: Lang = languages.find((l) => l === chosen) ?? pack?.default_language ?? "de";
  const Current = page.Page;

  return (
    <div class="edu-app">
      <a class="skip" href="#edu-main">
        Skip to content
      </a>
      <header class="edu-bar-top">
        <span class="edu-brand">
          <i aria-hidden="true" />
          Agent Edu Suite
        </span>
        <nav aria-label="Edu suite">
          {PAGES.map((p) => (
            <Link key={p.path} href={p.path} current={p === page}>
              {p.label}
            </Link>
          ))}
        </nav>
        <div class="edu-selects">
          <label>
            <span>Pack</span>
            <select value={pack?.id ?? ""} disabled={!packs?.length} onChange={(e) => {
                if (mayLeave()) {
                  void open(e.currentTarget.value);
                  if (page === LESSON) go("/edu/quests"); // the address names the old pack
                } else e.currentTarget.value = pack?.id ?? "";
              }}>
              {(packs ?? []).map((p) => (
                <option key={p.id} value={p.id}>
                  {p.client} · {tx(p.title, lang)}
                </option>
              ))}
            </select>
          </label>
          <label>
            <span>Learn in</span>
            <select
              value={lang}
              onChange={(e) => {
                setChosen(e.currentTarget.value);
                remember("edu.lang", e.currentTarget.value);
              }}
            >
              {languages.map((l) => (
                <option key={l} value={l}>
                  {l.toUpperCase()}
                </option>
              ))}
            </select>
          </label>
        </div>
        <a class="edu-home" href="/">
          ← Back to Wallboard
        </a>
      </header>
      <main id="edu-main" ref={main} tabIndex={-1}>
        <Failure error={error} />
        {error && !pack && (
          <button type="button" class="edu-btn" onClick={() => void load()}>
            Try again
          </button>
        )}
        {!pack && !error && <p role="status">{packs?.length === 0 ? "No training pack is loaded. A demo reset brings back the starter pack." : "Loading…"}</p>}
        {pack && closed && <QuizLocked page />}
        {pack && (
          // Hidden, not removed: an unsaved draft must survive the quiz.
          <div class="edu-page" hidden={closed}>
            <Current
              key={`${page === LESSON ? path : page.path} ${pack.id}`}
              pack={pack}
              lang={lang}
              learner={learner}
              progress={progress}
              author={author}
              lead={lead}
              refresh={refresh}
              saved={saved}
              removed={() => void load()}
            />
          </div>
        )}
      </main>
      <footer class="edu-foot">
        <p>Synthetic training data. HelvetiaTel AG does not exist.</p>
      </footer>
    </div>
  );
}
