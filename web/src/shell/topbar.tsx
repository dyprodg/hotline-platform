// The status topbar, 48 px on every page: where you are, a reserved slot for
// critical alerts, the simulation badge, the Zurich clock, the quick
// switcher, persona and role, theme and kiosk. Fixed sizes throughout, so
// nothing in it moves the page when it changes.
import { useEffect, useState } from "preact/hooks";

import { follow } from "../nav.ts";
import { GROUPS, type Route } from "../routes.ts";
import { PLATFORM_ROLE_LABELS, type Session, setViewAs, signOut } from "../session.ts";
import { useMonitoring } from "../wallboard/monitoring.tsx";
import { Icon } from "./rail.tsx";
import { toggleTheme } from "./theme.ts";

type PersonaModule = typeof import("../persona.tsx");
let persona: Promise<PersonaModule> | undefined;

/** The persona selector of the CRM pages: a chunk shared with them. */
function Persona() {
  const [module, setModule] = useState<PersonaModule | null>(null);
  useEffect(() => {
    void (persona ??= import("../persona.tsx")).then(setModule, () => (persona = undefined));
  }, []);
  return module ? <module.PersonaBar /> : <div class="persona" />;
}

const time = new Intl.DateTimeFormat("en-CH", {
  timeZone: "Europe/Zurich",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
});

function Clock() {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 1000);
    return () => clearInterval(timer);
  }, []);
  return (
    <time class="clock" dateTime={now.toISOString()} title="Time at the hotline, Zurich">
      {time.format(now)}
    </time>
  );
}

export function Topbar(props: {
  route: Route;
  session: Session | null;
  monitor: boolean;
  kiosk: boolean;
  onKiosk: () => void;
  onSwitch: () => void;
}) {
  const { route, session } = props;
  const admin = session?.role === "admin";
  const viewAs = admin && session.effectiveRole !== "admin" ? session.effectiveRole : undefined;
  const critical = useMonitoring(props.monitor)?.alerts.filter((a) => a.severity === "critical") ?? [];
  const first = critical[0];
  return (
    <header class="topbar">
      <p class="crumb">
        <span class="crumb-group">{GROUPS[route.group]}</span>
        <span class="crumb-page">{route.title}</span>
      </p>
      {/* Always there and empty by default: an alert takes reserved space. */}
      <div class="emergency" role="status" data-testid="emergency">
        {first && (
          <a href="/" onClick={(event) => follow(event, "/")}>
            <span aria-hidden="true">⚠</span> Critical: <strong>{first.name}</strong>
            {critical.length > 1 && ` and ${critical.length - 1} more`}
          </a>
        )}
      </div>
      {route.crm && <Persona />}
      <span class="sim" title="All figures come from a simulation. HelvetiaTel AG does not exist.">
        Simulated
      </span>
      <Clock />
      <button
        type="button"
        class="pill"
        title="Quick switcher: jump to a page or a customer"
        aria-keyshortcuts="Meta+K Control+K"
        onClick={props.onSwitch}
      >
        <span class="visually-hidden">Quick switcher </span>
        <kbd>⌘K</kbd>
      </button>
      {viewAs ? (
        <button type="button" class="pill role-badge" data-testid="role-badge" title="Back to your own role" onClick={() => setViewAs("")}>
          View as {PLATFORM_ROLE_LABELS[viewAs]} <span aria-hidden="true">×</span>
          <span class="visually-hidden">, reset</span>
        </button>
      ) : (
        session?.role &&
        (admin ? (
          <a class="pill role-badge" data-testid="role-badge" href="/admin/users" onClick={(event) => follow(event, "/admin/users")}>
            Role · {PLATFORM_ROLE_LABELS[session.role]}
          </a>
        ) : (
          <span class="pill role-badge" data-testid="role-badge">
            Role · {PLATFORM_ROLE_LABELS[session.role]}
          </span>
        ))
      )}
      {session?.auth && (
        <button type="button" class="pill" onClick={() => void signOut()} title={`Signed in as ${session.user}`}>
          Sign out
        </button>
      )}
      <button type="button" class="pill pill-icon" title="Switch between dark and light" onClick={toggleTheme}>
        <Icon i="contrast" />
        <span class="visually-hidden">Dark or light theme</span>
      </button>
      <button type="button" class="pill pill-icon" aria-pressed={props.kiosk} aria-keyshortcuts="F" title="Wall screen mode (F)" onClick={props.onKiosk}>
        <Icon i="expand" />
        <span class="visually-hidden">Wall screen mode</span>
      </button>
    </header>
  );
}
