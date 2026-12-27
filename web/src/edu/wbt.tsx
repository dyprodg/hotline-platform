// /edu/wbt/{pack}/{wbt} and /edu/wbt/{wbt}: one lesson under a fixed address,
// to be put into a mail, a wiki or a campaign.
import { useRef, useState } from "preact/hooks";

import { eduApi, tx } from "./api.ts";
import { Link, wbtPath, wbtRoute } from "./link.tsx";
import { ModulePlayer } from "./module.tsx";
import { type Ctx, Panel } from "./ui.tsx";

/** Copies the permalink of a lesson. */
export function CopyLink({ pack, wbt, title }: { pack: string; wbt: string; title: string }) {
  const [note, setNote] = useState("");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const copy = async () => {
    const url = location.origin + wbtPath(pack, wbt);
    try {
      await navigator.clipboard.writeText(url);
      setNote("✓ Copied");
    } catch {
      setNote(url); // no clipboard (plain HTTP): show it, to copy by hand
      return;
    }
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setNote(""), 3000);
  };
  return (
    <span class="edu-copy">
      <button type="button" class="edu-btn edu-btn-small" aria-label={`Copy link: ${title}`} onClick={() => void copy()}>
        ⧉ Copy link
      </button>
      <span role="status" class="edu-note">
        {note}
      </span>
    </span>
  );
}

export function Wbt({ pack, lang, learner, progress, refresh }: Ctx) {
  const [passed, setPassed] = useState(false);
  const route = wbtRoute(location.pathname);
  const module = (!route?.pack || route.pack === pack.id) && pack.wbt_modules.find((m) => m.id === route?.wbt);
  const back = new URLSearchParams(location.search).get("from") === "workspace";
  if (!module) {
    return (
      <>
        <header class="edu-title">
          <h1>Lesson not found</h1>
          <p>
            There is no lesson <code>{route?.wbt}</code> in {route?.pack ? <code>{route.pack}</code> : "any training pack"}. It may have been renamed or
            removed.
          </p>
        </header>
        <p>
          <Link href="/edu/quests" class="edu-btn">
            See all lessons
          </Link>
        </p>
      </>
    );
  }
  const title = tx(module.title, lang);
  return (
    <>
      <header class="edu-title">
        <h1 lang={lang}>{title}</h1>
        <p lang={lang}>{tx(module.summary, lang)}</p>
        <CopyLink pack={pack.id} wbt={module.id} title={title} />
      </header>
      <Panel id="edu-wbt-h" title="Micro-WBT" cls="edu-learn">
        <ModulePlayer
          key={module.id}
          module={module}
          pack={pack}
          lang={lang}
          submit={(answers) => eduApi.submitModule(learner, pack.id, module.id, answers)}
          onResult={(result) => {
            if (!result.passed) return;
            setPassed(true);
            void refresh();
          }}
        />
        <div class="edu-row edu-learn-foot">
          <Link href={back ? "/edu/workspace" : "/edu/quests"} class={passed ? "edu-btn edu-btn-main" : "edu-btn"}>
            {back ? "Back to the workspace" : "All lessons"}
          </Link>
          {!passed && progress?.passed_wbts.includes(module.id) && <span class="edu-note">✓ You have passed this lesson before.</span>}
        </div>
      </Panel>
    </>
  );
}
