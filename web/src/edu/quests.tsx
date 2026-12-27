// /edu/quests: one track per product family. Modules start right here, calls
// on the desk; the boss call says what still keeps it locked.
import { useRef, useState } from "preact/hooks";

import { eduApi, type Lang, type Module, type Pack, type Progress, type Quest, type QuestStep, tx } from "./api.ts";
import { Link, wbtPath } from "./link.tsx";
import { ModulePlayer } from "./module.tsx";
import { Bar, Chip, type Ctx, Panel } from "./ui.tsx";
import { CopyLink } from "./wbt.tsx";

const stepTitle = (pack: Pack, step: QuestStep, lang: Lang): string =>
  tx(
    step.kind === "wbt"
      ? pack.wbt_modules.find((m) => m.id === step.wbt_id)?.title
      : pack.scenarios.find((s) => s.id === step.scenario_id)?.title,
    lang,
  ) || step.id;

export function Quests(ctx: Ctx) {
  const { pack, lang, progress, learner, refresh } = ctx;
  const [open, setOpen] = useState<Module | null>(null);
  const [passed, setPassed] = useState(false);
  const opener = useRef("");

  const launch = (module: Module) => {
    opener.current = module.id;
    setPassed(false);
    setOpen(module);
  };
  const close = () => {
    setOpen(null);
    // Back to the button that opened the module.
    setTimeout(() => document.querySelector<HTMLElement>(`[data-module="${opener.current}"]`)?.focus());
  };

  return (
    <>
      <header class="edu-title">
        <h1>Catalog Quests</h1>
        <p>
          <strong>{progress?.xp ?? 0} XP</strong> · call streak <strong>{progress?.streak ?? 0}</strong> (best {progress?.best_streak ?? 0}). Only you
          see this.
        </p>
      </header>
      {open ? (
        <Panel
          id="edu-solo"
          title="Micro-WBT"
          cls="edu-learn"
          aside={
            <button type="button" class="edu-btn" onClick={close}>
              {passed ? "Back to the quests" : "Close"}
            </button>
          }
        >
          <ModulePlayer
            key={open.id}
            module={open}
            pack={pack}
            lang={lang}
            submit={(answers) => eduApi.submitModule(learner, pack.id, open.id, answers)}
            onResult={(result) => {
              if (!result.passed) return;
              setPassed(true);
              void refresh();
            }}
          />
        </Panel>
      ) : (
        <>
          <div class="edu-tracks">
            {pack.quests.map((quest) => (
              <Track key={quest.id} quest={quest} pack={pack} lang={lang} progress={progress} onModule={launch} />
            ))}
          </div>
          <Panel id="edu-lib" title="All micro-WBTs">
            <ul class="edu-lib">
              {pack.wbt_modules.map((m) => {
                const done = progress?.passed_wbts.includes(m.id);
                return (
                  <li key={m.id}>
                    <div>
                      <strong lang={lang}>
                        <Link href={wbtPath(pack.id, m.id)}>{tx(m.title, lang)}</Link>
                      </strong>
                      <span lang={lang}>{tx(m.summary, lang)}</span>
                      <span class="edu-note">
                        {m.estimated_minutes} min · {m.quiz.length} questions · {done ? "✓ passed" : `${m.xp_reward} XP`}
                      </span>
                      <CopyLink pack={pack.id} wbt={m.id} title={tx(m.title, lang)} />
                    </div>
                    <button
                      type="button"
                      class="edu-btn"
                      data-module={m.id}
                      aria-label={`${done ? "Repeat" : "Start"}: ${tx(m.title, lang)}`}
                      onClick={() => launch(m)}
                    >
                      {done ? "Repeat" : "Start"}
                    </button>
                  </li>
                );
              })}
            </ul>
          </Panel>
        </>
      )}
    </>
  );
}

function Track(props: { quest: Quest; pack: Pack; lang: Lang; progress: Progress | null; onModule: (module: Module) => void }) {
  const { quest, pack, lang, progress } = props;
  const mastery = progress?.mastery[quest.id] ?? 0;
  const done = (id: string) => progress?.completed_steps[quest.id]?.includes(id) ?? false;
  const products = pack.products.filter((p) => quest.product_ids.includes(p.id));
  const families = [...new Set(products.map((p) => p.category))].join(" · ");
  const title = `edu-q-${quest.id}`;
  return (
    <section class="edu-panel edu-track" aria-labelledby={title} data-done={mastery === 100}>
      <p class="edu-eyebrow">{families}</p>
      <h2 id={title} lang={lang}>
        {tx(quest.title, lang)}
      </h2>
      <p lang={lang}>{tx(quest.description, lang)}</p>
      <p class="edu-note">{products.map((p) => p.name).join(", ")}</p>
      <div class="edu-mastery">
        <Bar value={mastery} label={`Mastery of ${tx(quest.title, lang)}`} />
        <strong>{mastery} %</strong>
        <span class="edu-note">+{quest.xp_reward} XP when complete</span>
      </div>
      <ol class="edu-steps">
        {quest.steps.map((step) => {
          const name = stepTitle(pack, step, lang);
          const module = pack.wbt_modules.find((m) => m.id === step.wbt_id);
          const boss = step.kind === "boss_call";
          const locked = boss && !progress?.unlocked_boss_scenarios.includes(step.scenario_id ?? "");
          return (
            <li key={step.id} data-done={done(step.id)} data-boss={boss} data-locked={locked}>
              <span class="edu-step-mark" aria-hidden="true">
                {done(step.id) ? "✓" : locked ? "◆" : "○"}
              </span>
              <div>
                <strong lang={lang}>{name}</strong>
                <span class="edu-note">
                  {boss ? "Boss call" : step.kind === "wbt" ? "Micro-WBT + quiz" : "Practice call"} · {step.mastery_weight} % mastery
                  {step.min_score ? ` · score ${step.min_score}+` : ""}
                  {done(step.id) ? " · done" : ""}
                </span>
                {locked && (
                  <div class="edu-needs">
                    <Chip tone="sim">Locked</Chip> Opens with:
                    <ul>
                      {quest.boss_unlock.required_step_ids.map((id) => {
                        const need = quest.steps.find((s) => s.id === id);
                        return (
                          <li key={id}>
                            {done(id) ? "✓ done: " : "○ open: "}
                            <span lang={lang}>{need ? stepTitle(pack, need, lang) : id}</span>
                          </li>
                        );
                      })}
                      <li>
                        {mastery >= quest.boss_unlock.min_mastery ? "✓ done: " : "○ open: "}
                        {quest.boss_unlock.min_mastery} % mastery (now {mastery} %)
                      </li>
                    </ul>
                  </div>
                )}
              </div>
              {module && (
                <button type="button" class="edu-btn" aria-label={`Learn: ${name}`} onClick={() => props.onModule(module)} data-module={module.id}>
                  Learn
                </button>
              )}
              {!module && !locked && (
                <Link href={`/edu/desk?scenario=${step.scenario_id}`} class="edu-btn">
                  Take call<span class="visually-hidden">: {name}</span>
                </Link>
              )}
            </li>
          );
        })}
      </ol>
    </section>
  );
}
