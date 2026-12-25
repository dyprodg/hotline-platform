// /edu/studio: edit the parts of a pack with live validation, or dock a new
// client with one JSON document (written by hand or by a model).
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import { BASE, eduApi, EduError, type Issue, type Lang, LANGS, type Pack, type Part, PARTS, tx } from "./api.ts";
import { blank, entrySchema, Fields, type Item, type Schema } from "./form.tsx";
import { guardLeave, mayLeave } from "./link.tsx";
import { buildPrompt } from "./prompt.ts";
import { type Ctx, Failure, messageOf, Panel } from "./ui.tsx";

const TABS: { part: Part; label: string; one: string; prefix: string }[] = [
  { part: "products", label: "Products", one: "product", prefix: "prod_" },
  { part: "personas", label: "Personas & temper", one: "persona", prefix: "per_" },
  { part: "scenarios", label: "Scenarios", one: "scenario", prefix: "scn_" },
  { part: "wbts", label: "Micro-WBTs & quizzes", one: "module", prefix: "wbt_" },
  { part: "quests", label: "Quests", one: "quest", prefix: "quest_" },
];

type Tab = Part | "import";

interface Draft {
  part: Part;
  item: Item;
  /** Index in the pack; the length of the list for a new entry. */
  index: number;
  dirty: boolean;
}

export const listOf = (pack: Pack, part: Part): Item[] => pack[PARTS[part]] as unknown as Item[];

const withItem = (pack: Pack, d: Draft): Pack => {
  const list = [...listOf(pack, d.part)];
  list[d.index] = d.item;
  return { ...pack, [PARTS[d.part]]: list };
};

const freeId = (list: Item[], prefix: string): string => {
  let n = 1;
  while (list.some((x) => x["id"] === `${prefix}new_${n}`)) n++;
  return `${prefix}new_${n}`;
};

export function Studio(ctx: Ctx) {
  const { pack, lang, author, saved, removed } = ctx;
  const [tab, setTab] = useState<Tab>("products");
  const [schema, setSchema] = useState<Schema | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [issues, setIssues] = useState<Issue[] | null>(null);
  const [checking, setChecking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [done, setDone] = useState("");

  useEffect(() => {
    eduApi.schema().then(setSchema, (err: unknown) => setError(messageOf(err)));
  }, []);

  // The pack as it would be saved, checked by the service after every pause
  // in typing. Only the newest answer counts.
  const next = useMemo(() => (draft ? withItem(pack, draft) : pack), [pack, draft]);
  useEffect(() => {
    let old = false;
    setChecking(true);
    const timer = setTimeout(() => {
      eduApi
        .validate(next)
        .then((r) => !old && setIssues(r.issues))
        .catch((err: unknown) => !old && setError(messageOf(err)))
        .finally(() => !old && setChecking(false));
    }, 400);
    return () => {
      old = true;
      clearTimeout(timer);
    };
  }, [next]);

  const dirty = draft?.dirty ?? false;
  useEffect(() => {
    if (!dirty) return;
    const unload = (event: BeforeUnloadEvent) => event.preventDefault();
    guardLeave(() => confirm("Discard the unsaved changes?"));
    window.addEventListener("beforeunload", unload);
    return () => {
      guardLeave(null);
      window.removeEventListener("beforeunload", unload);
    };
  }, [dirty]);

  const current = TABS.find((t) => t.part === tab);
  const list = current ? listOf(pack, current.part) : [];
  const edit = (d: Draft | null) => {
    if (!mayLeave()) return;
    setDraft(d);
    setError("");
    setDone("");
  };
  const add = (from?: Item) => {
    if (!schema || !current) return;
    const item = from ? structuredClone(from) : (blank(entrySchema(schema, PARTS[current.part]), schema) as Item);
    item["id"] = freeId(list, current.prefix);
    edit({ part: current.part, item, index: list.length, dirty: true });
  };

  const run = async (work: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    setError("");
    setDone("");
    try {
      await work();
    } catch (err) {
      setError(messageOf(err));
      if (err instanceof EduError && err.issues.length > 0) setIssues(err.issues);
    } finally {
      setBusy(false);
    }
  };
  const save = () =>
    draft &&
    run(async () => {
      const result = await eduApi.savePart(pack.id, draft.part, draft.item);
      saved(result.pack);
      setDraft({ ...draft, dirty: false });
      setDone("Saved.");
    });
  const remove = () =>
    draft &&
    confirm(`Remove ${String(draft.item["id"])} from the pack?`) &&
    run(async () => {
      const rest = listOf(pack, draft.part).filter((_, i) => i !== draft.index);
      const result = await eduApi.savePack({ ...pack, [PARTS[draft.part]]: rest });
      setDraft(null);
      saved(result.pack);
      setDone("Removed.");
    });

  const isNew = draft !== null && draft.index >= listOf(pack, draft.part).length;
  const errors = issues?.filter((i) => i.severity === "error") ?? [];
  const warnings = issues?.filter((i) => i.severity === "warning") ?? [];

  return (
    <>
      <header class="edu-title">
        <h1>Authoring Studio</h1>
        <p>
          <span lang={lang}>{tx(pack.title, lang)}</span> · {pack.id} v{pack.version}
        </p>
        <div class="edu-row">
          <a class="edu-btn" href={`${BASE}/packs/${encodeURIComponent(pack.id)}/export`} download={`${pack.id}.json`}>
            ⤓ Export pack JSON
          </a>
          <a class="edu-btn" href={`${BASE}/schema`} download="edu-pack.v1.schema.json">
            ⤓ JSON Schema
          </a>
          <button type="button" class="edu-btn" onClick={() => mayLeave() && (setDraft(null), setTab("import"))}>
            ⤒ Import / AI generator
          </button>
        </div>
      </header>
      {!author && <p class="edu-lock">Read-only: product managers, supervisors and administrators may change packs.</p>}

      <div class="edu-tabs" role="group" aria-label="Part of the pack">
        {[...TABS.map((t) => ({ id: t.part as Tab, label: t.label })), { id: "import" as Tab, label: "Import & AI" }].map((t) => (
          <button
            key={t.id}
            type="button"
            aria-pressed={tab === t.id}
            onClick={() => {
              if (!mayLeave()) return;
              setDraft(null);
              setError("");
              setDone("");
              setTab(t.id);
            }}
          >
            {t.label}
          </button>
        ))}
      </div>

      {tab === "import" ? (
        <Import {...ctx} onImported={(p) => (saved(p), setTab("products"))} onDeleted={removed} />
      ) : (
        <div class="edu-studio">
          <Panel id="edu-items" title={current?.label ?? ""} cls="edu-items">
            <ul>
              {list.map((x, i) => {
                const name = typeof x["name"] === "string" ? x["name"] : tx(x["title"] as Pack["title"], lang);
                return (
                  <li key={String(x["id"])}>
                    <button
                      type="button"
                      aria-pressed={draft?.index === i}
                      onClick={() => current && edit({ part: current.part, item: x, index: i, dirty: false })}
                    >
                      <span lang={lang}>{name}</span>
                      <small>{String(x["id"])}</small>
                    </button>
                  </li>
                );
              })}
            </ul>
            <button type="button" class="edu-btn" disabled={!author || !schema} onClick={() => add()}>
              + New {current?.one}
            </button>
          </Panel>

          <Panel
            id="edu-form"
            title={draft ? `${isNew ? "New" : "Edit"} ${current?.one}` : "Editor"}
            cls="edu-form"
            aside={draft?.dirty ? <span class="edu-note">● Unsaved</span> : undefined}
          >
            {!draft && <p class="edu-note">Pick an entry on the left, or add a new one.</p>}
            {draft && schema && (
              <form
                noValidate
                onSubmit={(e) => {
                  e.preventDefault();
                  void save();
                }}
              >
                <fieldset class="edu-plain" disabled={!author}>
                  <legend class="visually-hidden">{String(draft.item["id"])}</legend>
                  <Fields
                    key={`${draft.part}-${draft.index}`}
                    root={schema}
                    pack={pack}
                    item={draft.item}
                    issues={issues ?? []}
                    lang={lang}
                    fixedId={!isNew}
                    schema={entrySchema(schema, PARTS[draft.part])}
                    value={draft.item}
                    path={`${PARTS[draft.part]}[${draft.index}]`}
                    top
                    onChange={(item) => {
                      setDraft({ ...draft, item, dirty: true });
                      setDone("");
                    }}
                  />
                  <div class="edu-row edu-save">
                    <button type="submit" class="edu-btn edu-btn-main" disabled={busy || !draft.dirty || checking || errors.length > 0}>
                      Save {current?.one}
                    </button>
                    {!isNew && (
                      <>
                        <button type="button" class="edu-btn" disabled={busy} onClick={() => add(draft.item)}>
                          Duplicate
                        </button>
                        <button type="button" class="edu-btn edu-end" disabled={busy} onClick={() => void remove()}>
                          Remove
                        </button>
                      </>
                    )}
                  </div>
                </fieldset>
              </form>
            )}
            <Failure error={error} />
            {done && (
              <p class="edu-ok" role="status">
                ✓ {done}
              </p>
            )}
          </Panel>

          <IssuePanel title="Live validation" checking={checking} errors={errors} warnings={warnings} known={issues !== null} />
        </div>
      )}
    </>
  );
}

function IssuePanel(props: { title: string; checking: boolean; known: boolean; errors: Issue[]; warnings: Issue[] }) {
  const { errors, warnings } = props;
  const group = (label: string, tone: string, glyph: string, items: Issue[]) =>
    items.length > 0 && (
      <>
        <h3>
          {glyph} {label}: {items.length}
        </h3>
        <ul class="edu-issues" data-tone={tone}>
          {items.map((i, n) => (
            <li key={n}>
              <code>{i.path || "pack"}</code>
              <span>{i.message}</span>
            </li>
          ))}
        </ul>
      </>
    );
  return (
    <Panel id="edu-valid" title={props.title} cls="edu-valid">
      <p role="status" class={props.known && errors.length === 0 && !props.checking ? "edu-ok" : "edu-note"}>
        {props.checking || !props.known
          ? "Checking…"
          : errors.length > 0
            ? "Errors keep the pack from being saved."
            : warnings.length > 0
              ? "✓ Can be saved. Look at the warnings."
              : "✓ No issues. The pack can be saved."}
      </p>
      {group("Errors", "breach", "■", errors)}
      {group("Warnings", "warn", "▲", warnings)}
    </Panel>
  );
}

function Import({ pack, author, onImported, onDeleted }: Ctx & { onImported: (pack: Pack) => void; onDeleted: () => void }) {
  const [json, setJson] = useState("");
  const [issues, setIssues] = useState<Issue[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState("");
  const [client, setClient] = useState({ name: "", industry: "", currency: "CHF", languages: ["de", "en"] as Lang[] });
  const prompt = useMemo(() => buildPrompt(client), [client]);
  const box = useRef<HTMLTextAreaElement>(null);

  const run = async (work: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    setError("");
    setIssues(null);
    try {
      await work();
    } catch (err) {
      setError(messageOf(err));
      if (err instanceof EduError && err.issues.length > 0) setIssues(err.issues);
    } finally {
      setBusy(false);
    }
  };
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(prompt);
      setCopied("✓ Copied. Paste it into your model and add the client's material.");
    } catch {
      box.current?.select();
      setCopied("The browser does not allow copying here. The prompt is selected: press Ctrl+C or ⌘C.");
    }
  };
  const field = (key: "name" | "industry" | "currency", label: string) => (
    <label>
      {label}
      <input type="text" value={client[key]} onInput={(e) => setClient({ ...client, [key]: e.currentTarget.value })} />
    </label>
  );

  return (
    <div class="edu-two">
      <Panel id="edu-prompt-h" title="1 · AI generator prompt">
        <p>
          Works with any model. Remove personal and confidential data from the client's material first, and have an expert check prices and rules
          afterwards.
        </p>
        <div class="edu-fields">
          {field("name", "Client")}
          {field("industry", "Industry")}
          {field("currency", "Currency")}
        </div>
        <fieldset class="edu-picks">
          <legend>Languages</legend>
          {LANGS.map((l) => (
            <label key={l}>
              <input
                type="checkbox"
                checked={client.languages.includes(l)}
                onChange={(e) => {
                  const on = e.currentTarget.checked;
                  setClient({ ...client, languages: LANGS.filter((x) => (x === l ? on : client.languages.includes(x))) });
                }}
              />
              {l.toUpperCase()}
            </label>
          ))}
        </fieldset>
        <label for="edu-prompt" class="visually-hidden">
          Generator prompt
        </label>
        <textarea id="edu-prompt" class="edu-code" ref={box} readOnly rows={12} value={prompt} />
        <div class="edu-row">
          <button type="button" class="edu-btn edu-btn-main" onClick={() => void copy()}>
            Copy AI generator prompt
          </button>
          <span class="edu-note" role="status">
            {copied}
          </span>
        </div>
      </Panel>

      <Panel id="edu-import-h" title="2 · Import edu-pack.v1">
        <p>Paste the JSON of the model or choose a file. A pack with the same id is replaced.</p>
        <label class="edu-file">
          Pack file
          <input
            type="file"
            accept="application/json,.json"
            onChange={(e) => {
              const file = e.currentTarget.files?.[0];
              if (file) void run(async () => setJson(await file.text()));
            }}
          />
        </label>
        <label for="edu-json">Pack JSON</label>
        <textarea
          id="edu-json"
          class="edu-code"
          rows={12}
          spellcheck={false}
          value={json}
          onInput={(e) => {
            setJson(e.currentTarget.value);
            setIssues(null);
          }}
        />
        <div class="edu-row">
          <button type="button" class="edu-btn" disabled={busy || !json.trim()} onClick={() => void run(async () => setIssues((await eduApi.validate(json)).issues))}>
            Check only
          </button>
          <button
            type="button"
            class="edu-btn edu-btn-main"
            disabled={busy || !author || !json.trim()}
            onClick={() => void run(async () => onImported((await eduApi.importPack(json)).pack))}
          >
            Import pack
          </button>
          <button type="button" class="edu-btn" onClick={() => (setJson(JSON.stringify(pack, null, 2)), setIssues(null))}>
            Load the current pack
          </button>
        </div>
        <Failure error={error} />
        {issues && (
          <IssuePanel
            title="Result"
            checking={busy}
            known
            errors={issues.filter((i) => i.severity === "error")}
            warnings={issues.filter((i) => i.severity === "warning")}
          />
        )}
        <p class="edu-note">
          Packs live in memory: export yours before a restart or a demo reset.{" "}
          {author && (
            <button
              type="button"
              class="edu-btn edu-btn-small edu-end"
              disabled={busy}
              onClick={() =>
                confirm(`Delete the pack ${pack.id}? Export it first if you want to keep it.`) &&
                void run(async () => {
                  await eduApi.deletePack(pack.id);
                  onDeleted();
                })
              }
            >
              Delete {pack.id}
            </button>
          )}
        </p>
      </Panel>
    </div>
  );
}
