// Client-side navigation: pushState plus one listener, the app shell.
const listeners = new Set<() => void>();

export function onNavigate(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Goes to a page of this site without a reload. */
export function navigate(href: string): void {
  const url = new URL(href, location.href);
  if (url.origin !== location.origin) {
    location.assign(url.href);
    return;
  }
  if (url.pathname + url.search !== location.pathname + location.search) history.pushState(null, "", url.pathname + url.search);
  window.scrollTo(0, 0);
  for (const listener of listeners) listener();
}

/** Click handler for links to own pages: lets modified clicks through. */
export function follow(event: MouseEvent, href: string): void {
  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
  event.preventDefault();
  navigate(href);
}

/** Replaces the query of the current page, without a new history entry. */
export function setQuery(key: string, value: string | null): void {
  const url = new URL(location.href);
  if (value) url.searchParams.set(key, value);
  else url.searchParams.delete(key);
  history.replaceState(null, "", url.pathname + url.search);
}
