// Fair play: while a quiz runs in one tab, learning material in every other
// tab and window of this browser closes. Two ways lead there: a
// BroadcastChannel, at once and without a server, and the event stream of
// crm-service (internal/edu/guard.go), which also knows a quiz that began
// before this page was opened. It keeps honest people honest; a second device
// is out of its reach.
import { useEffect, useState } from "preact/hooks";

import { withViewAs } from "../session.ts";
import { BASE, learnerId } from "./api.ts";

const CHANNEL = "edu-guard";
/** The server drops a lock after 15 minutes (quizLockTTL); a quiz renews it. */
const RENEW_MS = 5 * 60_000;
const EXPIRE_MS = 15 * 60_000;

type Message = { type: "start" | "end"; tab: string } | { type: "hello" };
interface Status {
  quizzes: { tab: string }[];
}

const newTab = () => `tab_${Array.from(crypto.getRandomValues(new Uint8Array(8)), (b) => b.toString(16).padStart(2, "0")).join("")}`;

export class QuizGuard {
  readonly tab: string;
  private readonly session: string;
  private readonly listeners = new Set<() => void>();
  /** Quizzes of other tabs, by the way they became known. */
  private readonly told = new Map<string, number>();
  private server = new Set<string>();
  private running: { wbt: string } | null = null;
  private channel: BroadcastChannel | null = null;
  private stream: EventSource | null = null;
  private renew: ReturnType<typeof setInterval> | undefined;
  /** Requests go out one after the other, or an end could overtake its start. */
  private queue: Promise<unknown> = Promise.resolve();

  constructor(session: string, tab = newTab()) {
    this.session = session;
    this.tab = tab;
  }

  /** Whether learning material must stay closed in this tab. */
  get locked(): boolean {
    const now = Date.now();
    for (const [tab, at] of this.told) if (now - at >= EXPIRE_MS) this.told.delete(tab);
    return this.running === null && (this.told.size > 0 || this.server.size > 0);
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  open(): void {
    if (typeof BroadcastChannel !== "undefined" && !this.channel) {
      this.channel = new BroadcastChannel(CHANNEL);
      this.channel.onmessage = (event: MessageEvent<Message>) => this.hear(event.data);
      this.say({ type: "hello" });
    }
    document.addEventListener("visibilitychange", this.connect);
    window.addEventListener("pagehide", this.leave);
    window.addEventListener("pageshow", this.back);
    this.connect();
  }

  close(): void {
    document.removeEventListener("visibilitychange", this.connect);
    window.removeEventListener("pagehide", this.leave);
    window.removeEventListener("pageshow", this.back);
    this.stream?.close();
    this.channel?.close();
    this.stream = this.channel = null;
    this.told.clear();
    this.server.clear();
  }

  /** Locks the other tabs; the returned function ends the quiz. */
  start(wbt: string): () => void {
    const quiz = { wbt };
    this.running = quiz;
    this.announce();
    clearInterval(this.renew);
    this.renew = setInterval(() => this.announce(), RENEW_MS);
    this.changed();
    return () => {
      if (this.running !== quiz) return;
      this.running = null;
      clearInterval(this.renew);
      this.say({ type: "end", tab: this.tab });
      this.post("quiz-end");
      this.changed();
    };
  }

  private announce(): void {
    if (!this.running) return;
    this.say({ type: "start", tab: this.tab });
    this.post("quiz-start", this.running.wbt);
  }

  private hear(message: Message): void {
    if (message.type === "hello") {
      if (this.running) this.say({ type: "start", tab: this.tab });
      return;
    }
    if (message.type === "start") {
      this.told.set(message.tab, Date.now());
    } else {
      this.told.delete(message.tab);
      this.server.delete(message.tab);
    }
    this.changed();
  }

  /**
   * One stream per visible page. A hidden tab hears the channel, and gives
   * its connection back: over HTTP/1.1 a browser has only six per site.
   */
  private readonly connect = (): void => {
    if (document.visibilityState === "hidden") {
      this.stream?.close();
      this.stream = null;
      return;
    }
    if (this.stream || typeof EventSource === "undefined") return;
    this.say({ type: "hello" });
    this.stream = new EventSource(`${BASE}/guard/stream?session=${encodeURIComponent(this.session)}`);
    this.stream.addEventListener("guard", (event) => {
      const { quizzes } = JSON.parse((event as MessageEvent<string>).data) as Status;
      const next = new Set(quizzes.map((q) => q.tab).filter((tab) => tab !== this.tab));
      // What the server has seen ending is over, whatever the channel said.
      for (const tab of this.server) if (!next.has(tab)) this.told.delete(tab);
      this.server = next;
      this.changed();
    });
  };

  private readonly leave = (): void => {
    if (!this.running) return;
    this.say({ type: "end", tab: this.tab });
    this.send("quiz-end", undefined, true);
  };
  /** The page came back from the back/forward cache with its quiz. */
  private readonly back = (event: PageTransitionEvent): void => {
    if (event.persisted) this.announce();
  };

  private say(message: Message): void {
    this.channel?.postMessage(message);
  }
  private post(path: string, wbt?: string): void {
    this.queue = this.queue.then(() => this.send(path, wbt));
  }
  /** A guard that cannot be reached must not stop the quiz. */
  private send(path: string, wbt?: string, keepalive = false): Promise<unknown> {
    return fetch(`${BASE}/guard/${path}`, {
      method: "POST",
      headers: withViewAs({ "Content-Type": "application/json" }),
      body: JSON.stringify({ session: this.session, tab: this.tab, ...(wbt && { wbt_id: wbt }) }),
      keepalive,
    }).catch(() => undefined);
  }
  private changed(): void {
    for (const listener of this.listeners) listener();
  }
}

let guard: QuizGuard | null = null;
/** The guard of this tab. */
export const quizGuard = (): QuizGuard => (guard ??= new QuizGuard(learnerId()));

/** Whether a quiz in another tab closes learning material here. */
export function useQuizLock(): boolean {
  const [locked, setLocked] = useState(() => quizGuard().locked);
  useEffect(() => {
    const update = () => setLocked(quizGuard().locked);
    update();
    const stop = quizGuard().subscribe(update);
    const timer = setInterval(update, 60_000); // a lock that has run out
    return () => {
      stop();
      clearInterval(timer);
    };
  }, []);
  return locked;
}
