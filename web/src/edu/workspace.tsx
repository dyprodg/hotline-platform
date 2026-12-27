// /edu/workspace: the desk of an agent between calls. Ready takes simulated
// calls, Sim Idle takes none and lets mandatory or assigned lessons pop up.
// The queue and every deadline live in crm-service (internal/edu/workspace.go).
import { useCallback, useEffect, useRef, useState } from "preact/hooks";

import { type CampaignView, eduApi, type Lang, type Presence, type PushOffer, tx, type Workspace } from "./api.ts";
import { clock } from "./desk.tsx";
import { go, Link, wbtPath } from "./link.tsx";
import { REASON_LABEL } from "./transcripts.tsx";
import { Bar, Chip, type Ctx, Failure, LEVEL_LABEL, messageOf, Panel } from "./ui.tsx";

const PRESENCE_LABEL: Record<Presence, string> = {
  offline: "○ Offline",
  ready: "● Ready",
  sim_idle: "◐ Sim Idle",
  in_call: "☎ In call",
  training_wbt: "▤ In training",
};
const PRESENCE_NOTE: Record<Presence, string> = {
  offline: "You get neither calls nor lessons.",
  ready: "Simulated calls come in. Every call is recorded as a transcript that only you can open.",
  sim_idle: "No calls come in. A lesson that waits for you pops up here.",
  in_call: "You are in a practice call.",
  training_wbt: "You are out of the queue until the lesson is passed.",
};
const PICKS: Presence[] = ["ready", "sim_idle", "offline"];
const OFFER_SECONDS = 30;
const POLL_MS = 4000;

interface Seen {
  desk: Workspace;
  /** When it arrived; the server sends seconds, so its clock may differ. */
  at: number;
}

export function WorkspacePage({ pack, lang, learner }: Ctx) {
  const [seen, setSeen] = useState<Seen | null>(null);
  const [campaigns, setCampaigns] = useState<CampaignView[]>([]);
  const [now, setNow] = useState(() => Date.now());
  const [declined, setDeclined] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  /** Answers may overtake each other; only the newest request counts. */
  const turn = useRef(0);

  const ask = useCallback(async (request: () => Promise<Workspace>) => {
    const mine = ++turn.current;
    const desk = await request();
    if (mine === turn.current) {
      setSeen({ desk, at: Date.now() });
      setNow(Date.now());
      setError("");
    }
    return desk;
  }, []);
  const poll = useCallback(() => {
    ask(() => eduApi.workspace(learner, pack.id)).catch((err: unknown) => setError(messageOf(err)));
  }, [ask, learner, pack.id]);

  const presence = seen?.desk.presence;
  useEffect(() => {
    poll();
    eduApi.campaigns(learner, pack.id).then(setCampaigns, () => {});
  }, [poll]);
  useEffect(() => {
    if (!presence || presence === "offline") return;
    const timer = setInterval(poll, POLL_MS);
    return () => clearInterval(timer);
  }, [presence, poll]);

  const offer = seen?.desk.offer;
  const left = offer && seen ? Math.max(0, offer.expires_in - Math.floor((now - seen.at) / 1000)) : 0;
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  useEffect(() => {
    if (offer && left === 0) poll(); // the server has put it back into the queue
  }, [offer?.id, left === 0]);

  const act = async (request: () => Promise<Workspace>): Promise<Workspace | null> => {
    if (busy) return null;
    setBusy(true);
    try {
      return await ask(request);
    } catch (err) {
      poll();
      setError(messageOf(err));
      return null;
    } finally {
      setBusy(false);
    }
  };
  const pick = (p: Presence) => {
    setDeclined(0);
    void act(() => eduApi.setPresence(learner, pack.id, p));
  };
  const answer = async (o: PushOffer, accept: boolean) => {
    const desk = await act(() => eduApi.answerOffer(learner, pack.id, o.id, accept));
    if (accept && desk) go(`${wbtPath(pack.id, o.wbt_id)}?from=workspace`);
  };

  const desk = seen?.desk;
  const call = desk && desk.calls.length > 0 ? desk.calls[declined % desk.calls.length] : undefined;
  return (
    <>
      <header class="edu-title">
        <h1>Agent Workspace</h1>
        <p>Your desk between calls. Nothing here touches the real phone queue.</p>
      </header>
      <section class="edu-presence" aria-label="Presence" data-presence={presence}>
        <strong data-testid="edu-presence" role="status">
          {presence ? PRESENCE_LABEL[presence] : "Loading…"}
        </strong>
        {desk && presence !== "offline" && (
          <span class="edu-note" role="timer" aria-label="Time in this state">
            {clock((now - Date.parse(desk.since)) / 1000)}
          </span>
        )}
        <div class="edu-tabs" role="group" aria-label="Change presence">
          {PICKS.map((p) => (
            <button key={p} type="button" aria-pressed={presence === p} disabled={!desk || busy} onClick={() => pick(p)}>
              {PRESENCE_LABEL[p].slice(2)}
            </button>
          ))}
        </div>
        {presence && <span class="edu-note">{PRESENCE_NOTE[presence]}</span>}
      </section>
      <Failure error={error} />

      {presence === "in_call" && (
        <p>
          <Link href="/edu/desk" class="edu-btn edu-btn-main">
            Back to the call
          </Link>
        </p>
      )}
      {presence === "training_wbt" && desk?.training_wbt_id && (
        <p>
          <Link href={`${wbtPath(pack.id, desk.training_wbt_id)}?from=workspace`} class="edu-btn edu-btn-main">
            Go on with the lesson
          </Link>
        </p>
      )}
      {call && (
        <section class="edu-panel edu-incoming" aria-labelledby="edu-incoming-h" data-testid="edu-incoming">
          <p class="edu-eyebrow">Simulated inbound call</p>
          <h2 id="edu-incoming-h" lang={lang}>
            {tx(call.title, lang)}
          </h2>
          <p class="edu-row">
            <Chip>{LEVEL_LABEL[call.difficulty]}</Chip>
            {call.reason && <Chip tone="sim">Mission: {REASON_LABEL[call.reason]}</Chip>}
            <Chip tone="info">● Transcript is recorded</Chip>
          </p>
          <div class="edu-row">
            <Link href={`/edu/desk?scenario=${call.scenario_id}&start=1`} class="edu-btn edu-btn-main">
              Answer
            </Link>
            <button type="button" class="edu-btn" onClick={() => setDeclined(declined + 1)}>
              Next call instead
            </button>
          </div>
        </section>
      )}

      <div class="edu-two">
        <Panel id="edu-queue-h" title="Lessons waiting for an idle moment">
          {desk?.queue.length === 0 && <p class="edu-ok">✓ Nothing is waiting.</p>}
          <ul class="edu-lib edu-lib-one">
            {desk?.queue.map((item) => (
              <li key={item.wbt_id}>
                <div>
                  <strong lang={lang}>{tx(item.title, lang)}</strong>
                  <span class="edu-note">
                    {item.source === "campaign" ? "Mandatory" : "From a mission"} · {item.minutes} min
                    {item.snoozed > 0 && ` · snoozed ${item.snoozed}×`}
                  </span>
                </div>
                <Link href={wbtPath(pack.id, item.wbt_id)} class="edu-btn">
                  Open<span class="visually-hidden">: {tx(item.title, lang)}</span>
                </Link>
              </li>
            ))}
          </ul>
        </Panel>
        <Panel id="edu-camp-h" title="Mandatory campaigns">
          {campaigns.length === 0 && <p class="edu-note">No campaign is running.</p>}
          <ul class="edu-check">
            {campaigns.map((c) => (
              <li key={c.id} data-on={c.done}>
                <strong>
                  {c.done ? "✓" : "○"} {c.title}
                </strong>
                <span>
                  {c.done ? "Done" : "Open"}
                  {c.due_at && ` · due ${c.due_at.slice(0, 10)}`}
                </span>
              </li>
            ))}
          </ul>
          <p>
            <Link href="/edu/transcripts">My transcripts and missions</Link>
          </p>
        </Panel>
      </div>
      {offer && left > 0 && <PushPopup key={offer.id} offer={offer} left={left} lang={lang} busy={busy} onAnswer={(yes) => void answer(offer, yes)} />}
    </>
  );
}

function PushPopup(props: { offer: PushOffer; left: number; lang: Lang; busy: boolean; onAnswer: (accept: boolean) => void }) {
  const { offer, left, lang } = props;
  const box = useRef<HTMLElement>(null);
  useEffect(() => box.current?.focus(), []);
  return (
    <section
      class="edu-popup"
      role="alertdialog"
      aria-labelledby="edu-push-h"
      aria-describedby="edu-push-d"
      tabIndex={-1}
      ref={box}
      onKeyDown={(e) => e.key === "Escape" && props.onAnswer(false)}
    >
      <p class="edu-eyebrow">{offer.source === "campaign" ? "Mandatory lesson" : "Lesson from a mission"}</p>
      <h2 id="edu-push-h" lang={lang}>
        {tx(offer.title, lang)}
      </h2>
      <p id="edu-push-d">It takes about {offer.minutes} min. You leave the queue while you learn.</p>
      <div class="edu-row">
        <Bar value={Math.round((100 * left) / OFFER_SECONDS)} label="Time to answer" tone={left > 10 ? "ok" : "warn"} />
        <span class="edu-note" data-testid="edu-countdown">
          {left} s, then it comes back later
        </span>
      </div>
      <div class="edu-row">
        <button type="button" class="edu-btn edu-btn-main" disabled={props.busy} onClick={() => props.onAnswer(true)}>
          Accept & Start
        </button>
        <button type="button" class="edu-btn" disabled={props.busy} onClick={() => props.onAnswer(false)}>
          Snooze / Later
        </button>
      </div>
    </section>
  );
}
