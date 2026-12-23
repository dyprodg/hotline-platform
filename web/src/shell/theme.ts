// Colour theme and kiosk mode. The theme follows the system unless someone
// picked one (localStorage "hp.theme"); a wall screen in kiosk mode is dark
// unless the URL asks for ?theme=light. Kiosk starts with ?kiosk=1: layout
// only, without the fullscreen API, so a wall PC needs no click.
export type Theme = "dark" | "light";

const THEME_KEY = "hp.theme";

const pick = (value: string | null | undefined): Theme | null => (value === "dark" || value === "light" ? value : null);

function stored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function remember(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // Private mode: the choice lasts for this page only.
  }
}

export const kioskAsked = () => new URLSearchParams(location.search).get("kiosk") === "1";

/** Sets <html data-theme>, or removes it to follow the system. */
export function applyTheme(kiosk: boolean): void {
  const theme = pick(new URLSearchParams(location.search).get("theme")) ?? (kiosk ? "dark" : pick(stored(THEME_KEY)));
  if (theme) document.documentElement.dataset["theme"] = theme;
  else delete document.documentElement.dataset["theme"];
}

export function currentTheme(): Theme {
  return (
    pick(document.documentElement.dataset["theme"]) ??
    (window.matchMedia?.("(prefers-color-scheme: dark)").matches ? "dark" : "light")
  );
}

/** Switches between dark and light and keeps the choice. */
export function toggleTheme(): Theme {
  const next = currentTheme() === "dark" ? "light" : "dark";
  remember(THEME_KEY, next);
  document.documentElement.dataset["theme"] = next;
  return next;
}

export const railStored = () => stored("hp.rail");

/** Whether a key press belongs to a field rather than to a shortcut. */
export const typing = (event: KeyboardEvent) =>
  event.metaKey ||
  event.ctrlKey ||
  event.altKey ||
  (event.target instanceof HTMLElement && event.target.closest("input, textarea, select, [contenteditable]") !== null);
