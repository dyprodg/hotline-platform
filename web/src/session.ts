// The login lives in wallboard-api (internal/app/wallboard/auth.go). When it
// is on, an expired session answers 401 and the page sends the browser to the
// login, which brings it back afterwards. When it is off, nothing changes.

export type Session = { auth: false } | { auth: true; user: string };

/** Asks who is signed in; null when the service cannot tell right now. */
export async function loadSession(): Promise<Session | null> {
  try {
    const response = await fetch("/api/v1/session", { cache: "no-store" });
    if (!response.ok) return null;
    const body: unknown = await response.json();
    if (typeof body !== "object" || body === null || !("auth" in body)) return null;
    if (body.auth === true && "user" in body && typeof body.user === "string") return { auth: true, user: body.user };
    return { auth: false };
  } catch {
    return null;
  }
}

/** Goes to the login page and back to this page afterwards. */
export function toLogin(): void {
  location.assign(`/login?next=${encodeURIComponent(location.pathname + location.search)}`);
}

/** Ends the session on the server, which also clears the cookie. */
export async function signOut(): Promise<void> {
  try {
    await fetch("/api/v1/logout", { method: "POST", headers: { Accept: "application/json" } });
  } finally {
    location.assign("/login");
  }
}
