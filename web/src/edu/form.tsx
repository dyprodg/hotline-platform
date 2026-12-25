// An editor for one part of a pack, built from the JSON Schema the service
// publishes: a new field in internal/edu/types.go shows up here on its own.
// References become pickers of what the pack really holds.
import { useState } from "preact/hooks";

import { type Issue, type Lang, LANGS, type Pack } from "./api.ts";

export interface Schema {
  $ref?: string;
  $defs?: Record<string, Schema>;
  type?: string;
  description?: string;
  properties?: Record<string, Schema>;
  required?: string[];
  items?: Schema;
  enum?: string[];
  const?: unknown;
  minimum?: number;
  maximum?: number;
  minItems?: number;
  maxItems?: number;
  pattern?: string;
  maxLength?: number;
}

export type Item = Record<string, unknown>;

const refName = (schema: Schema): string => schema.$ref?.split("/").pop() ?? "";

export const resolve = (schema: Schema, root: Schema): Schema => (schema.$ref ? (root.$defs?.[refName(schema)] ?? {}) : schema);

/** The schema of an entry of a list of the pack, e.g. of "products". */
export const entrySchema = (root: Schema, list: string): Schema => resolve(root.properties?.[list]?.items ?? {}, root);

/** A new value with every required field; numbers start at their minimum. */
export function blank(schema: Schema, root: Schema): unknown {
  const s = resolve(schema, root);
  if (s.const !== undefined) return s.const;
  if (s.enum) return s.enum[0];
  switch (s.type) {
    case "object": {
      const out: Item = {};
      for (const key of s.required ?? []) out[key] = blank(s.properties?.[key] ?? {}, root);
      return out;
    }
    case "array": {
      const entry = resolve(s.items ?? {}, root);
      return entry.type === "object" ? Array.from({ length: s.minItems ?? 0 }, () => blank(entry, root)) : [];
    }
    case "integer":
      return s.minimum ?? 0;
    case "boolean":
      return false;
    default:
      return "";
  }
}

interface Option {
  id: string;
  name: string;
}

/** What a reference field may point to; null when the field is no reference. */
export function optionsFor(field: string, pack: Pack, item: Item, lang: Lang): Option[] | null {
  const named = (list: readonly { id: string; title: Partial<Record<Lang, string>> }[]) => list.map((x) => ({ id: x.id, name: x.title[lang] || x.id }));
  switch (field) {
    case "product_ids":
      return pack.products.map((p) => ({ id: p.id, name: p.name }));
    case "policy_ids":
      return named(pack.policies);
    case "persona_id":
      return pack.personas.map((p) => ({ id: p.id, name: p.name }));
    case "rubric_id":
      return named(pack.qa_rubrics);
    case "wbt_id":
    case "wbt_ids":
      return named(pack.wbt_modules);
    case "scenario_id":
      return named(pack.scenarios);
    case "expected_action":
    case "forbidden_actions":
      return pack.actions.map((a) => ({ id: a.code, name: a.label[lang] || a.code }));
    case "required_step_ids":
      return ((item["steps"] as { id: string }[] | undefined) ?? []).filter((s) => s.id).map((s) => ({ id: s.id, name: s.id }));
    default:
      return null;
  }
}

const humanize = (field: string): string => {
  const words = field.replace(/_/g, " ").replace(/\bids?\b/g, "").replace(/\bwbt\b/g, "WBT").replace(/\bxp\b/g, "XP").trim() || "id";
  return words.charAt(0).toUpperCase() + words.slice(1);
};

const isEmpty = (v: unknown): boolean =>
  v === undefined || v === "" || (typeof v === "object" && v !== null && Object.values(v).every(isEmpty));

/**
 * The fields in reading order: the service sorts properties by name, but
 * "required" keeps the order of the Go struct. Optional fields come last.
 */
export const fieldsOf = (schema: Schema): [string, Schema][] => {
  const props = schema.properties ?? {};
  const names = new Set([...(schema.required ?? []), ...Object.keys(props)]);
  return [...names].flatMap((n) => (props[n] ? [[n, props[n]] as [string, Schema]] : []));
};

interface Props {
  root: Schema;
  pack: Pack;
  /** The whole entry, for references inside it. */
  item: Item;
  issues: Issue[];
  lang: Lang;
  /** The id of a stored entry is its key and cannot change. */
  fixedId: boolean;
}

/** The fields of an object. path points into the pack, like the issues do. */
export function Fields(props: Props & { schema: Schema; value: Item; path: string; top?: boolean; onChange: (value: Item) => void }) {
  const { schema, value, path, onChange, top = false, ...rest } = props;
  return (
    <>
      {fieldsOf(schema).map(([field, sub]) => {
        const optional = !schema.required?.includes(field);
        return (
          <Field
            key={field}
            {...rest}
            field={field}
            schema={sub}
            value={value[field]}
            path={`${path}.${field}`}
            optional={optional}
            readOnly={top && field === "id" && props.fixedId}
            onChange={(next) => {
              const out = { ...value };
              // An optional field that is empty is left out of the document.
              if (optional && isEmpty(next)) delete out[field];
              else out[field] = next;
              onChange(out);
            }}
          />
        );
      })}
    </>
  );
}

function Field(
  props: Props & { field: string; schema: Schema; value: unknown; path: string; optional: boolean; readOnly: boolean; onChange: (value: unknown) => void },
) {
  const { field, value, path, root, pack, item, lang, issues, onChange } = props;
  const schema = resolve(props.schema, root);
  const help = props.schema.description ?? schema.description;
  const own = issues.filter((i) => i.path === path);
  const id = `f-${path.replace(/[^\w]+/g, "-")}`;
  const described = own.length > 0 ? `${id}-e` : undefined;
  const label = humanize(field) + (props.optional ? " (optional)" : "");
  const notes = (
    <>
      {own.length > 0 && (
        <small id={`${id}-e`} class="edu-field-error">
          {own.map((i) => `${i.severity === "error" ? "■" : "▲"} ${i.message}`).join(" ")}
        </small>
      )}
    </>
  );
  const common = { id, "aria-invalid": own.length > 0, "aria-describedby": described, title: help };

  // Copy or word stems per language of the pack.
  const type = refName(props.schema);
  if (type === "Text" || type === "Keywords") {
    const texts = (value ?? {}) as Partial<Record<Lang, string | string[]>>;
    return (
      <fieldset class="edu-langs">
        <legend title={help}>{label}</legend>
        {LANGS.filter((l) => pack.languages.includes(l)).map((l) => {
          const at = issues.filter((i) => i.path === `${path}.${l}` || i.path.startsWith(`${path}.${l}[`));
          return (
            <label key={l}>
              <span>{l.toUpperCase()}</span>
              {type === "Text" ? (
                <textarea
                  rows={field === "title" || field === "label" ? 1 : 2}
                  lang={l}
                  aria-invalid={at.length > 0}
                  value={(texts[l] as string | undefined) ?? ""}
                  onInput={(e) => onChange({ ...texts, [l]: e.currentTarget.value })}
                />
              ) : (
                <Words lang={l} invalid={at.length > 0} value={(texts[l] as string[] | undefined) ?? []} onChange={(words) => {
                  const next = { ...texts, [l]: words };
                  if (words.length === 0) delete next[l];
                  onChange(next);
                }} />
              )}
              {at.length > 0 && <small class="edu-field-error">■ {at[0]?.message}</small>}
            </label>
          );
        })}
        {notes}
      </fieldset>
    );
  }

  const options = optionsFor(field, pack, item, lang);
  if (schema.type === "array") {
    const list = (value as unknown[] | undefined) ?? [];
    if (options) {
      // A reference to something that is gone stays visible, so it can be removed.
      const gone = (list as string[]).filter((v) => !options.some((o) => o.id === v)).map((v) => ({ id: v, name: `${v} (missing)` }));
      return (
        <fieldset class="edu-picks">
          <legend title={help}>{label}</legend>
          {[...options, ...gone].map((o) => (
            <label key={o.id}>
              <input
                type="checkbox"
                checked={list.includes(o.id)}
                onChange={(e) => onChange(e.currentTarget.checked ? [...list, o.id] : list.filter((v) => v !== o.id))}
              />
              {o.name}
            </label>
          ))}
          {notes}
        </fieldset>
      );
    }
    const entry = resolve(schema.items ?? {}, root);
    const text = refName(schema.items ?? {}) === "Text";
    return (
      <fieldset class="edu-list">
        <legend title={help}>{label}</legend>
        {list.map((x, i) => {
          const set = (next: unknown) => onChange(list.map((old, j) => (i === j ? next : old)));
          return (
            <div class="edu-entry" key={i}>
              <p class="edu-row">
                <strong>
                  {label} {i + 1}
                </strong>
                <button type="button" class="edu-btn edu-btn-small" aria-label={`Remove ${label} ${i + 1}`} onClick={() => onChange(list.filter((_, j) => j !== i))}>
                  Remove
                </button>
              </p>
              {text ? (
                <Field {...props} field="text" schema={schema.items ?? {}} value={x} path={`${path}[${i}]`} optional={false} onChange={set} />
              ) : (
                <Fields {...props} schema={entry} value={x as Item} path={`${path}[${i}]`} top={false} onChange={set} />
              )}
            </div>
          );
        })}
        <button
          type="button"
          class="edu-btn edu-btn-small"
          disabled={schema.maxItems !== undefined && list.length >= schema.maxItems}
          onClick={() => onChange([...list, blank(schema.items ?? {}, root)])}
        >
          Add to {label.toLowerCase()}
        </button>
        {notes}
      </fieldset>
    );
  }
  if (schema.type === "object") {
    return (
      <fieldset class="edu-list">
        <legend title={help}>{label}</legend>
        <Fields {...props} schema={schema} value={(value ?? {}) as Item} path={path} top={false} onChange={onChange} />
        {notes}
      </fieldset>
    );
  }

  const text = value === undefined ? "" : String(value);
  const choices = options ?? schema.enum?.map((v) => ({ id: v, name: v.replace(/_/g, " ") }));
  return (
    <div class="edu-field">
      <label for={id}>{label}</label>
      {choices ? (
        <select {...common} value={text} onChange={(e) => onChange(e.currentTarget.value)}>
          {(props.optional || !choices.some((o) => o.id === text)) && <option value={props.optional ? "" : text}>{text || "–"}</option>}
          {choices.map((o) => (
            <option key={o.id} value={o.id}>
              {o.name}
            </option>
          ))}
        </select>
      ) : schema.type === "integer" ? (
        <input
          {...common}
          type="number"
          step={1}
          min={schema.minimum}
          max={schema.maximum}
          value={text}
          onInput={(e) => {
            const n = e.currentTarget.valueAsNumber;
            onChange(Number.isNaN(n) ? (props.optional ? undefined : 0) : Math.trunc(n));
          }}
        />
      ) : (
        <input {...common} type="text" readOnly={props.readOnly} value={text} onInput={(e) => onChange(e.currentTarget.value)} />
      )}
      {notes}
    </div>
  );
}

/** Word stems, separated by commas. Keeps what is typed until the field is left. */
function Words(props: { lang: Lang; value: string[]; invalid: boolean; onChange: (words: string[]) => void }) {
  const [draft, setDraft] = useState<string | null>(null);
  return (
    <input
      type="text"
      lang={props.lang}
      placeholder="stem, stem"
      aria-invalid={props.invalid}
      value={draft ?? props.value.join(", ")}
      onInput={(e) => {
        const text = e.currentTarget.value;
        setDraft(text);
        props.onChange(text.split(",").map((w) => w.trim()).filter(Boolean));
      }}
      onBlur={() => setDraft(null)}
    />
  );
}
