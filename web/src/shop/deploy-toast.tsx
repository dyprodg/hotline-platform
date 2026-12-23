// A quiet note at the bottom of /helvetiatel while the platform behind the
// demo rolls out an update: "Update rollt gerade aus (sha) — Live ansehen".
// It follows the public deploy board (deploy/api.ts), shows a green check
// for a few seconds once the rollout is live and hides itself when the board
// is idle. A failed rollout is not a customer's concern: the toast just
// goes. No inline styles; the state is a data attribute.
import { useEffect, useRef, useState } from "preact/hooks";

import { type DeployStatus, isActive, watchDeploy } from "../deploy/api.ts";
import "./deploy-toast.css";

/** How long the check stays after a rollout went live, and the fade-out. */
export const LIVE_MS = 6000;
export const FADE_MS = 300;

type View = { kind: "active" | "live"; sha: string };

export function DeployToast() {
  const [view, setView] = useState<View | null>(null);
  const [open, setOpen] = useState(false);
  const dismissed = useRef("");
  const seenActive = useRef(false);
  const hideTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const fadeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  useEffect(() => {
    const hide = () => {
      clearTimeout(hideTimer.current);
      setOpen(false);
      clearTimeout(fadeTimer.current);
      fadeTimer.current = setTimeout(() => setView(null), FADE_MS);
    };
    const show = (v: View) => {
      clearTimeout(fadeTimer.current);
      clearTimeout(hideTimer.current);
      setView(v);
      setOpen(true);
    };
    const stop = watchDeploy((s: DeployStatus) => {
      if (isActive(s.phase)) {
        seenActive.current = true;
        if (dismissed.current !== `${s.short_sha}:active`) show({ kind: "active", sha: s.short_sha });
      } else if (s.phase === "live" && seenActive.current) {
        seenActive.current = false;
        show({ kind: "live", sha: s.short_sha });
        hideTimer.current = setTimeout(hide, LIVE_MS);
      } else if (s.phase !== "live") {
        seenActive.current = false;
        hide();
      }
    });
    return () => {
      stop();
      clearTimeout(hideTimer.current);
      clearTimeout(fadeTimer.current);
    };
  }, []);

  if (!view) return null;
  const sha = view.sha ? ` (${view.sha})` : "";
  return (
    <div class="ht-dtoast" data-kind={view.kind} data-open={String(open)} role="status" aria-live="polite">
      <span class="ht-dtoast-icon" aria-hidden="true">
        {view.kind === "live" ? "✓" : ""}
      </span>
      {view.kind === "active" ? (
        <p class="ht-dtoast-text">
          Update rollt gerade aus<span class="ht-dtoast-sha">{sha}</span> —{" "}
          <a class="ht-dtoast-link" href="/deploy">
            Live ansehen →
          </a>
        </p>
      ) : (
        <p class="ht-dtoast-text">
          Update ist live<span class="ht-dtoast-sha">{sha}</span>
        </p>
      )}
      <button
        type="button"
        class="ht-dtoast-close"
        aria-label="Hinweis schliessen"
        onClick={() => {
          dismissed.current = `${view.sha}:${view.kind}`;
          setOpen(false);
          setTimeout(() => setView(null), FADE_MS);
        }}
      >
        ×
      </button>
    </div>
  );
}
