// An aptitude question between two steps of a call. The call timer stands
// still while it is open, and the answer never reaches the scorecard.
import { useEffect, useRef, useState } from "preact/hooks";

import { type AptitudeQuestion, type AptitudeResult, eduApi, type Mandate } from "./api.ts";
import { Chip, Failure, messageOf } from "./ui.tsx";

export const MANDATE_LABEL: Record<Mandate, string> = {
  retention: "Retention",
  second_level: "2nd level",
  tech_escalation: "Tech escalation",
  b2b: "B2B",
};

export function AptitudeCard(props: { question: AptitudeQuestion; learner: string; onDone: () => void }) {
  const { question } = props;
  const [picked, setPicked] = useState<number | null>(null);
  const [result, setResult] = useState<AptitudeResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const head = useRef<HTMLHeadingElement>(null);
  useEffect(() => head.current?.focus(), [result]);

  const send = async (event: Event) => {
    event.preventDefault();
    if (picked === null || busy) return;
    setBusy(true);
    setError("");
    try {
      setResult(await eduApi.answerAptitude(props.learner, question, picked));
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form class="edu-quiz edu-aptitude" onSubmit={send} data-testid="edu-aptitude">
      <div class="edu-row">
        <Chip tone="info">Aptitude · {MANDATE_LABEL[question.mandate]}</Chip>
        <span class="edu-note">The caller waits and the clock stands still. This never changes the score of the call.</span>
      </div>
      <h3 ref={head} tabIndex={-1}>
        {result ? (result.correct ? "✓ Right" : "✗ Not quite") : "A quick question in between"}
      </h3>
      <fieldset disabled={result !== null}>
        <legend lang={question.language}>{question.question}</legend>
        {question.options.map((option, i) => (
          <label key={i} data-mark={result ? (i === result.correct_index ? "right" : i === picked ? "wrong" : undefined) : undefined}>
            <input type="radio" name="edu-aptitude" required checked={picked === i} onChange={() => setPicked(i)} />
            <span lang={question.language}>{option}</span>
            {result && i === result.correct_index && <em>✓ right answer</em>}
          </label>
        ))}
      </fieldset>
      {result && (
        <p class="edu-explain" lang={question.language}>
          {result.explanation}
        </p>
      )}
      <Failure error={error} />
      <div class="edu-row">
        {!result && (
          <button type="submit" class="edu-btn edu-btn-main" disabled={busy || picked === null}>
            Answer
          </button>
        )}
        <button type="button" class={result ? "edu-btn edu-btn-main" : "edu-btn"} onClick={props.onDone}>
          {result ? "Back to the call" : "Skip"}
        </button>
      </div>
    </form>
  );
}
