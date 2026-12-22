// /admin/users: Multi-User Identity, View-as-Role Switcher, 6-Role Permission
// & Route Matrix, and Hash-Chained Audit Log Explorer.
import "./admin.css";

import { useEffect, useState } from "preact/hooks";

import { crm, MIN_PASSWORD_LENGTH, type UserAccount } from "../api/crm.ts";
import { formatCount } from "../format.ts";
import { loadAgents } from "../persona.tsx";
import {
  currentSession,
  getViewAs,
  onSession,
  onViewAs,
  PLATFORM_ROLE_LABELS,
  PLATFORM_ROLES,
  type PlatformRole,
  type Session,
  setViewAs,
} from "../session.ts";
import { Section, Stat, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, Icon, Modal, PageHead, toneOf, useLoad } from "../workspace/ui.tsx";
import { AuditExplorer } from "./audit.tsx";

const ROLE_ORDER: readonly PlatformRole[] = ["admin", "supervisor", "agent_l2", "agent_l1", "wfm_planner", "product_manager"];

const PAGE_PERMS: { path: string; label: string; roles: readonly PlatformRole[] }[] = [
  { path: "/", label: "Live wallboard (/)", roles: PLATFORM_ROLES },
  { path: "/flow", label: "Traffic flow (/flow)", roles: PLATFORM_ROLES },
  { path: "/crm", label: "Customer 360 (/crm)", roles: ["agent_l1", "agent_l2", "product_manager", "supervisor", "admin"] },
  { path: "/catalog", label: "Catalog studio (/catalog)", roles: ["agent_l1", "agent_l2", "product_manager", "supervisor", "admin"] },
  { path: "/queues", label: "Second-level queue (/queues)", roles: ["agent_l2", "wfm_planner", "supervisor", "admin"] },
  { path: "/agents", label: "Agents & policies (/agents)", roles: ["wfm_planner", "supervisor", "admin"] },
  { path: "/call-lab", label: "Call Lab (/call-lab)", roles: ["agent_l1", "agent_l2", "supervisor", "admin"] },
  { path: "/report", label: "Parquet report (/report)", roles: ["wfm_planner", "product_manager", "supervisor", "admin"] },
  { path: "/admin/users", label: "Accounts & governance (/admin/users)", roles: ["admin"] },
];

const WRITE_PERMS: { id: string; label: string; roles: readonly PlatformRole[] }[] = [
  { id: "desk", label: "Customer desk (onboarding, master data, cancel, retain, pay)", roles: ["agent_l1", "agent_l2", "supervisor", "admin"] },
  { id: "backoffice", label: "Back-office billing & dunning (manual invoices, items, dun, provider cancel)", roles: ["agent_l2", "supervisor", "admin"] },
  { id: "catalog", label: "Catalog & pricing (products, Kombi bundles, retention, price announcements)", roles: ["product_manager", "admin"] },
  { id: "lifecycle", label: "Lifecycle ticker (advance simulated business date)", roles: ["supervisor", "admin"] },
  { id: "l2", label: "L2 case governance & agent policy limits", roles: ["agent_l2", "supervisor", "admin"] },
  { id: "users", label: "User accounts CRUD & Argon2id password resets", roles: ["admin"] },
];

const USERNAME_RE = /^[a-z0-9][a-z0-9._-]{2,31}$/;

/** Evaluates password strength against the 10-character Argon2id minimum. */
export function passwordStrength(pw: string): { score: 0 | 1 | 2 | 3; label: string } {
  const len = [...pw].length;
  if (len === 0) return { score: 0, label: `Minimum ${MIN_PASSWORD_LENGTH} characters` };
  if (len < MIN_PASSWORD_LENGTH) return { score: 1, label: `Too short (${len}/${MIN_PASSWORD_LENGTH})` };
  let variety = 0;
  if (/[a-z]/.test(pw)) variety++;
  if (/[A-Z]/.test(pw)) variety++;
  if (/\d/.test(pw)) variety++;
  if (/[^A-Za-z0-9]/.test(pw)) variety++;
  if (len >= 14 && variety >= 3) return { score: 3, label: `Strong (${len} chars)` };
  if (len >= 12 || variety >= 3) return { score: 2, label: `Good (${len} chars)` };
  return { score: 2, label: `Fair (${len} chars)` };
}

function PasswordMeter({ password }: { password: string }) {
  const s = passwordStrength(password);
  const segClass = (idx: number) => {
    if (s.score < idx) return "pw-seg";
    if (s.score === 1) return "pw-seg pw-seg-weak";
    if (s.score === 2) return "pw-seg pw-seg-fair";
    return "pw-seg pw-seg-good";
  };
  return (
    <div class="pw-meter" aria-live="polite">
      <span class="pw-bars" aria-hidden="true">
        <span class={segClass(1)} />
        <span class={segClass(2)} />
        <span class={segClass(3)} />
      </span>
      <span>{s.label} · Hashed server-side with Argon2id</span>
    </div>
  );
}

export function Page() {
  const [session, setSession] = useState<Session | null>(() => currentSession());
  const [viewAs, setViewAsState] = useState<PlatformRole | "">(() => getViewAs());
  const [refresh, setRefresh] = useState(0);
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<UserAccount | null>(null);
  const [resetting, setResetting] = useState<UserAccount | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
  const [busyUser, setBusyUser] = useState<string | null>(null);

  useEffect(() => {
    const offSession = onSession(setSession);
    const offView = onViewAs(() => setViewAsState(getViewAs()));
    return () => {
      offSession();
      offView();
    };
  }, []);

  const effectiveRole: PlatformRole = viewAs || (session?.role === "admin" ? "admin" : session?.effectiveRole) || "admin";
  const actingAsAdmin = effectiveRole === "admin";
  const agents = useLoad(() => loadAgents(), []);
  // Skip GET /v1/users while simulating a non-admin role so we don't fire expected 403 console noise.
  const users = useLoad(
    async (signal) => (actingAsAdmin ? crm.listUsers({ signal }) : null),
    [actingAsAdmin, refresh],
  );

  const items = users.data?.items ?? [];
  const activeCount = items.filter((u) => u.active).length;
  const bootstrapCount = items.filter((u) => u.source === "bootstrap").length;
  const crmCount = items.filter((u) => u.source === "crm").length;
  const bump = () => setRefresh((n) => n + 1);

  const pickRole = (role: PlatformRole) => {
    setViewAs(role === "admin" ? "" : role);
    setActionError(null);
  };

  const removeAccount = async (u: UserAccount) => {
    setBusyUser(u.username);
    setActionError(null);
    try {
      await crm.deleteUser(u.username);
      bump();
    } catch (err) {
      setActionError(err);
    } finally {
      setBusyUser(null);
    }
  };

  const allowedPages = PAGE_PERMS.filter((p) => p.roles.includes(effectiveRole)).map((p) => p.path);
  const allowedWrites = WRITE_PERMS.filter((w) => w.roles.includes(effectiveRole)).map((w) => w.id);

  return (
    <>
      <PageHead title="Accounts and governance">
        <p>
          Multi-user Argon2id account directory, live Admin “View as Role” simulator, 6-role permission matrix, and tamper-evident
          SHA-256 audit log explorer.
        </p>
      </PageHead>

      <Section id="view-as" title="Admin “View as Role” live switcher" aside={`Effective role: ${PLATFORM_ROLE_LABELS[effectiveRole]}`}>
        <div class="view-as-panel" data-testid="view-as-bar">
          <div class="role-switcher" role="group" aria-label="Switch live platform role view">
            {ROLE_ORDER.map((r) => (
              <button
                key={r}
                type="button"
                class="role-btn"
                aria-pressed={effectiveRole === r}
                data-testid={`view-as-${r}`}
                onClick={() => pickRole(r)}
              >
                {PLATFORM_ROLE_LABELS[r]}
              </button>
            ))}
          </div>
          <div class="view-as-summary" role="status" data-testid="view-as-status">
            <p>
              <strong>Active header:</strong>{" "}
              {viewAs ? (
                <>
                  <code>X-Hotline-View-As: {viewAs}</code> (navigation & CRM writes enforce {PLATFORM_ROLE_LABELS[viewAs]} permissions)
                </>
              ) : (
                "None — acting with full Admin privileges."
              )}
            </p>
            <p>
              <strong>Visible routes ({allowedPages.length}):</strong> {allowedPages.join(", ")}
            </p>
            <p>
              <strong>Permitted write domains ({allowedWrites.length}):</strong>{" "}
              {allowedWrites.length > 0 ? allowedWrites.join(", ") : "Read-only (no CRM write domains)"}
            </p>
          </div>
        </div>
      </Section>

      <Section
        id="accounts"
        title="User accounts directory"
        aside={
          actingAsAdmin ? (
            <button
              type="button"
              class="button button-primary button-small"
              data-testid="create-user-btn"
              onClick={() => setCreating(true)}
            >
              <Icon name="plus" size={14} /> Create account
            </button>
          ) : (
            <button type="button" class="button button-small" onClick={() => pickRole("admin")}>
              Return to Admin view
            </button>
          )
        }
      >
        {!actingAsAdmin ? (
          <div class="note note-warn" role="status" data-testid="users-blocked-note">
            <p>
              Viewing as <strong>{PLATFORM_ROLE_LABELS[effectiveRole]}</strong> — account administration (
              <code>GET /v1/users</code>, account CRUD & password resets) requires the <strong>Admin</strong> role.{" "}
              <button type="button" class="button button-small" onClick={() => pickRole("admin")}>
                Switch back to Admin
              </button>
            </p>
          </div>
        ) : (
          <>
            <dl class="stats">
              <Stat id="kpi-users-total" label="Total accounts" value={users.data ? formatCount(items.length) : "–"} />
              <Stat id="kpi-users-active" label="Active accounts" value={users.data ? formatCount(activeCount) : "–"} />
              <Stat id="kpi-users-bootstrap" label="Bootstrap (GitOps)" value={users.data ? formatCount(bootstrapCount) : "–"} />
              <Stat id="kpi-users-crm" label="CRM-managed (Argon2id)" value={users.data ? formatCount(crmCount) : "–"} />
            </dl>
            <ErrorNote error={actionError ?? users.error} />
            <TableBox label="User accounts table">
              <table data-testid="users-table">
                <caption class="visually-hidden">Dashboard user accounts</caption>
                <thead>
                  <tr>
                    <th scope="col">Username</th>
                    <th scope="col">Display name</th>
                    <th scope="col">Email</th>
                    <th scope="col">Platform role</th>
                    <th scope="col">Linked agent</th>
                    <th scope="col">Source</th>
                    <th scope="col">Status</th>
                    <th scope="col">
                      <span class="visually-hidden">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((u) => {
                    const isSelf = session?.user === u.username;
                    return (
                      <tr key={u.username} data-testid={`user-${u.username}`}>
                        <th scope="row">
                          <code>{u.username}</code>
                          {isSelf && <span class="muted"> (you)</span>}
                        </th>
                        <td>{u.display_name}</td>
                        <td>{u.email || "–"}</td>
                        <td>{PLATFORM_ROLE_LABELS[u.role]}</td>
                        <td>{u.agent_id ? <code>{u.agent_id}</code> : "–"}</td>
                        <td>
                          {u.source === "bootstrap" ? (
                            <span class="source-tag source-bootstrap">Bootstrap · Sealed Secret</span>
                          ) : (
                            <span class="source-tag">CRM · {u.has_password ? "Argon2id" : "No password"}</span>
                          )}
                        </td>
                        <td>
                          <Chip tone={toneOf(u.active ? "active" : "inactive")}>{u.active ? "Active" : "Inactive"}</Chip>
                        </td>
                        <td>
                          {u.source === "bootstrap" ? (
                            <span class="muted">Read-only</span>
                          ) : (
                            <div class="row-actions">
                              <button type="button" class="button button-small" onClick={() => setEditing(u)}>
                                Edit <span class="visually-hidden">{u.username}</span>
                              </button>
                              <button type="button" class="button button-small" onClick={() => setResetting(u)}>
                                Reset password <span class="visually-hidden">for {u.username}</span>
                              </button>
                              <button
                                type="button"
                                class="button button-small"
                                disabled={isSelf || busyUser === u.username}
                                onClick={() => void removeAccount(u)}
                              >
                                Delete <span class="visually-hidden">{u.username}</span>
                              </button>
                            </div>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                  {users.data && items.length === 0 && (
                    <tr>
                      <td colSpan={8} class="empty">
                        No accounts found.
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </TableBox>
          </>
        )}
      </Section>

      <Section id="role-matrix" title="6-role permission & route matrix" aside={`Highlighting ${PLATFORM_ROLE_LABELS[effectiveRole]}`}>
        <TableBox label="Platform role permission matrix">
          <table class="matrix" data-testid="role-matrix">
            <caption class="visually-hidden">Workspace routes and CRM write domains per platform role</caption>
            <thead>
              <tr>
                <th scope="col">Route / Write domain</th>
                {PLATFORM_ROLES.map((r) => (
                  <th key={r} scope="col" class={r === effectiveRole ? "col-active" : undefined}>
                    {PLATFORM_ROLE_LABELS[r]}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              <tr class="group">
                <th scope="rowgroup" colSpan={PLATFORM_ROLES.length + 1}>
                  Workspace pages
                </th>
              </tr>
              {PAGE_PERMS.map((p) => (
                <tr key={p.path}>
                  <th scope="row">{p.label}</th>
                  {PLATFORM_ROLES.map((r) => (
                    <td key={r} class={r === effectiveRole ? "col-active" : undefined}>
                      {p.roles.includes(r) ? (
                        <span class="yes">
                          <Icon name="check" size={16} /> Yes
                        </span>
                      ) : (
                        <span class="no">No</span>
                      )}
                    </td>
                  ))}
                </tr>
              ))}
              <tr class="group">
                <th scope="rowgroup" colSpan={PLATFORM_ROLES.length + 1}>
                  CRM API write domains
                </th>
              </tr>
              {WRITE_PERMS.map((w) => (
                <tr key={w.id}>
                  <th scope="row">{w.label}</th>
                  {PLATFORM_ROLES.map((r) => (
                    <td key={r} class={r === effectiveRole ? "col-active" : undefined}>
                      {w.roles.includes(r) ? (
                        <span class="yes">
                          <Icon name="check" size={16} /> Yes
                        </span>
                      ) : (
                        <span class="no">No</span>
                      )}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
      </Section>

      <AuditExplorer refreshKey={refresh} />

      {creating && (
        <CreateUserDialog
          agents={agents.data ?? []}
          onClose={() => setCreating(false)}
          onCreated={() => {
            setCreating(false);
            bump();
          }}
        />
      )}
      {editing && (
        <EditUserDialog
          user={editing}
          agents={agents.data ?? []}
          isSelf={session?.user === editing.username}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            bump();
          }}
        />
      )}
      {resetting && (
        <ResetPasswordDialog
          user={resetting}
          onClose={() => setResetting(null)}
          onDone={() => {
            setResetting(null);
            bump();
          }}
        />
      )}
    </>
  );
}

function CreateUserDialog({
  agents,
  onClose,
  onCreated,
}: {
  agents: { id: string; name: string }[];
  onClose: () => void;
  onCreated: () => void;
}) {
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<PlatformRole>("agent_l1");
  const [agentId, setAgentId] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const cleanUser = username.trim().toLowerCase();
  const valid =
    USERNAME_RE.test(cleanUser) &&
    displayName.trim().length >= 2 &&
    [...password].length >= MIN_PASSWORD_LENGTH &&
    (!email.trim() || /^[^@\s]+@[^@\s]+$/.test(email.trim()));

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError(null);
    try {
      await crm.createUser({
        username: cleanUser,
        display_name: displayName.trim(),
        email: email.trim(),
        role,
        password,
        ...(agentId ? { agent_id: agentId } : {}),
      });
      onCreated();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title="Create user account" id="create-user-title" testId="create-user-dialog" wide onClose={onClose}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <div class="field-grid">
          <div class="field">
            <label for="cu-username">Username</label>
            <input
              id="cu-username"
              required
              autocomplete="off"
              value={username}
              placeholder="e.g. clara.l1"
              onInput={(e) => setUsername((e.currentTarget as HTMLInputElement).value)}
            />
            <span class="field-hint">3–32 chars: a–z, 0–9, dot, dash or underscore.</span>
          </div>
          <div class="field">
            <label for="cu-display">Display name</label>
            <input
              id="cu-display"
              required
              value={displayName}
              placeholder="e.g. Clara Muster"
              onInput={(e) => setDisplayName((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="field">
            <label for="cu-email">Synthetic email (@example.com)</label>
            <input
              id="cu-email"
              type="email"
              value={email}
              placeholder="clara.muster@example.com"
              onInput={(e) => setEmail((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="cu-role">Platform role</label>
            <select id="cu-role" value={role} onChange={(e) => setRole((e.currentTarget as HTMLSelectElement).value as PlatformRole)}>
              {PLATFORM_ROLES.map((r) => (
                <option key={r} value={r}>
                  {PLATFORM_ROLE_LABELS[r]}
                </option>
              ))}
            </select>
          </div>
          <div class="field">
            <label for="cu-agent">Linked agent profile (optional)</label>
            <select id="cu-agent" value={agentId} onChange={(e) => setAgentId((e.currentTarget as HTMLSelectElement).value)}>
              <option value="">None</option>
              {agents.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name} ({a.id})
                </option>
              ))}
            </select>
          </div>
        </div>
        <div class="field">
          <label for="cu-password">Password (minimum {MIN_PASSWORD_LENGTH} characters)</label>
          <input
            id="cu-password"
            type="password"
            required
            autocomplete="new-password"
            value={password}
            onInput={(e) => setPassword((e.currentTarget as HTMLInputElement).value)}
          />
          <PasswordMeter password={password} />
        </div>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !valid}>
            {busy ? "Hashing & creating…" : "Create account"}
          </button>
          <button type="button" class="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function EditUserDialog({
  user,
  agents,
  isSelf,
  onClose,
  onSaved,
}: {
  user: UserAccount;
  agents: { id: string; name: string }[];
  isSelf: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [displayName, setDisplayName] = useState(user.display_name);
  const [email, setEmail] = useState(user.email);
  const [role, setRole] = useState<PlatformRole>(user.role);
  const [agentId, setAgentId] = useState(user.agent_id ?? "");
  const [active, setActive] = useState(user.active);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const changed =
    displayName.trim() !== user.display_name ||
    email.trim() !== user.email ||
    role !== user.role ||
    agentId !== (user.agent_id ?? "") ||
    active !== user.active;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!changed || busy) return;
    setBusy(true);
    setError(null);
    try {
      await crm.patchUser(user.username, {
        ...(displayName.trim() !== user.display_name ? { display_name: displayName.trim() } : {}),
        ...(email.trim() !== user.email ? { email: email.trim() } : {}),
        ...(role !== user.role ? { role } : {}),
        ...(agentId !== (user.agent_id ?? "") ? { agent_id: agentId } : {}),
        ...(active !== user.active ? { active } : {}),
      });
      onSaved();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title={`Edit account · ${user.username}`} id="edit-user-title" testId="edit-user-dialog" onClose={onClose}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <div class="field-grid">
          <div class="field">
            <label for="eu-display">Display name</label>
            <input id="eu-display" required value={displayName} onInput={(e) => setDisplayName((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="eu-email">Email</label>
            <input id="eu-email" type="email" value={email} onInput={(e) => setEmail((e.currentTarget as HTMLInputElement).value)} />
          </div>
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="eu-role">Platform role</label>
            <select id="eu-role" disabled={isSelf} value={role} onChange={(e) => setRole((e.currentTarget as HTMLSelectElement).value as PlatformRole)}>
              {PLATFORM_ROLES.map((r) => (
                <option key={r} value={r}>
                  {PLATFORM_ROLE_LABELS[r]}
                </option>
              ))}
            </select>
          </div>
          <div class="field">
            <label for="eu-agent">Linked agent profile</label>
            <select id="eu-agent" value={agentId} onChange={(e) => setAgentId((e.currentTarget as HTMLSelectElement).value)}>
              <option value="">None</option>
              {agents.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name} ({a.id})
                </option>
              ))}
            </select>
          </div>
        </div>
        <label class="check">
          <input type="checkbox" checked={active} disabled={isSelf} onChange={(e) => setActive((e.currentTarget as HTMLInputElement).checked)} />
          Account active {isSelf ? "(cannot deactivate your own account)" : ""}
        </label>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !changed}>
            {busy ? "Saving…" : "Save account"}
          </button>
          <button type="button" class="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ResetPasswordDialog({ user, onClose, onDone }: { user: UserAccount; onClose: () => void; onDone: () => void }) {
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const valid = [...password].length >= MIN_PASSWORD_LENGTH;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError(null);
    try {
      await crm.resetPassword(user.username, password);
      onDone();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title={`Reset password · ${user.username}`} id="reset-pw-title" testId="reset-password-dialog" onClose={onClose}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <p class="muted">Setting a new Argon2id password immediately invalidates all active sessions for {user.username}.</p>
        <div class="field">
          <label for="rp-password">New password (minimum {MIN_PASSWORD_LENGTH} characters)</label>
          <input
            id="rp-password"
            type="password"
            required
            autocomplete="new-password"
            value={password}
            onInput={(e) => setPassword((e.currentTarget as HTMLInputElement).value)}
          />
          <PasswordMeter password={password} />
        </div>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !valid}>
            {busy ? "Updating…" : "Reset password"}
          </button>
          <button type="button" class="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
