// A micro learning module: two or three cards, then a quiz. The desk plays it
// while the call is on hold, the quest page plays it on its own.
import { useEffect, useRef, useState } from "preact/hooks";

import { type Lang, type Module, type Pack, type QuizResult, tx } from "./api.ts";
import { quizGuard, useQuizLock } from "./guard.ts";
import { Chip, Failure, messageOf, QuizLocked, Rewards } from "./ui.tsx";

export function ModulePlayer(props: {
  module: Module;
  pack: Pack;
  lang: Lang;
  submit: (answers: number[]) => Promise<QuizResult>;
  onResult?: (result: QuizResult) => void;
}) {
  const { module, lang } = props;
  const [card, setCard] = useState(0);
  const [answers, setAnswers] = useState<Record<number, number>>({});
  const [result, setResult] = useState<QuizResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const head = useRef<HTMLHeadingElement>(null);
  const quiz = card >= module.cards.length;
  const step = module.cards[card];
  const locked = useQuizLock();

  // While the quiz is open, the material in every other tab is closed.
  const running = quiz && !result;
  useEffect(() => (running ? quizGuard().start(module.id) : undefined), [running, module.id]);

  // The heading takes the focus on every step, so a screen reader reads on.
  useEffect(() => head.current?.focus(), [card, result]);

  const send = async (event: Event) => {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const graded = await props.submit(module.quiz.map((_, i) => answers[i] ?? -1));
      setResult(graded);
      props.onResult?.(graded);
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div class="edu-module" data-testid="edu-module">
      <p class="edu-module-meta">
        <Chip tone="info">Micro-WBT</Chip>
        <strong lang={lang}>{tx(module.title, lang)}</strong>
        <span>
          {quiz ? "Quiz" : `Card ${card + 1} of ${module.cards.length}`} · about {module.estimated_minutes} min
        </span>
      </p>
      {!quiz && locked && <QuizLocked />}
      {!quiz && !locked && step && (
        <article class="edu-card">
          <h3 ref={head} tabIndex={-1} lang={lang}>
            {tx(step.title, lang)}
          </h3>
          <p lang={lang}>{tx(step.body, lang)}</p>
          <div class="edu-row">
            <button type="button" class="edu-btn" disabled={card === 0} onClick={() => setCard(card - 1)}>
              Back
            </button>
            <button type="button" class="edu-btn edu-btn-main" onClick={() => setCard(card + 1)}>
              {card + 1 < module.cards.length ? "Next card" : "Start quiz"}
            </button>
          </div>
        </article>
      )}
      {quiz && (
        <form class="edu-quiz" onSubmit={send}>
          <h3 ref={head} tabIndex={-1}>
            {result
              ? `${result.passed ? "✓ Passed" : "▲ Not passed yet"}: ${result.score_percent} % (needs ${result.pass_percent} %)`
              : "Quiz"}
          </h3>
          {module.quiz.map((q, i) => {
            const graded = result?.answers[i];
            return (
              <fieldset key={q.id} disabled={result !== null}>
                <legend lang={lang}>{tx(q.question, lang)}</legend>
                {q.options.map((option, o) => (
                  <label key={o} data-mark={graded ? (o === graded.correct_index ? "right" : o === graded.answer ? "wrong" : undefined) : undefined}>
                    <input
                      type="radio"
                      name={`${module.id}-${q.id}`}
                      required
                      checked={answers[i] === o}
                      onChange={() => setAnswers({ ...answers, [i]: o })}
                    />
                    <span lang={lang}>{tx(option, lang)}</span>
                    {graded && o === graded.correct_index && <em>✓ right answer</em>}
                    {graded && o === graded.answer && !graded.correct && <em>✗ your answer</em>}
                  </label>
                ))}
                {graded && (
                  <p class="edu-explain" lang={lang}>
                    {tx(q.explanation, lang)}
                  </p>
                )}
              </fieldset>
            );
          })}
          <Failure error={error} />
          {result?.passed && <Rewards delta={result.delta} pack={props.pack} lang={lang} />}
          <div class="edu-row">
            {!result && (
              <>
                <button
                  type="button"
                  class="edu-btn"
                  onClick={() => {
                    setAnswers({});
                    setCard(module.cards.length - 1);
                  }}
                >
                  Cancel the quiz, back to the cards
                </button>
                <button type="submit" class="edu-btn edu-btn-main" disabled={busy}>
                  Check answers
                </button>
              </>
            )}
            {result && !result.passed && (
              <button
                type="button"
                class="edu-btn edu-btn-main"
                onClick={() => {
                  setResult(null);
                  setAnswers({});
                  setCard(0);
                }}
              >
                Read the cards again
              </button>
            )}
          </div>
        </form>
      )}
    </div>
  );
}
