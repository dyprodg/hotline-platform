import type { ComponentChildren } from "preact";

export function Stat(props: { label: string; value: string; note?: string | undefined; id: string }) {
  return (
    <div class="stat">
      <dt>{props.label}</dt>
      <dd>
        <span class="stat-value" data-testid={props.id}>
          {props.value}
        </span>
        {props.note && <span class="stat-note">{props.note}</span>}
      </dd>
    </div>
  );
}

/** A table that scrolls sideways on small screens, also by keyboard. */
export function TableBox(props: { label: string; children: ComponentChildren }) {
  return (
    <div class="table-box" role="region" aria-label={props.label} tabIndex={0}>
      {props.children}
    </div>
  );
}

export function Section(props: {
  id: string;
  title: string;
  aside?: ComponentChildren;
  /** Extra classes, for example a panel's place in a page grid. */
  cls?: string;
  /** ok, warn or breach: the panel's edge says it, a glyph inside repeats it. */
  tone?: string | undefined;
  children: ComponentChildren;
}) {
  return (
    <section class={props.cls ? `section ${props.cls}` : "section"} aria-labelledby={props.id} data-tone={props.tone}>
      <header class="section-head">
        <h2 id={props.id}>{props.title}</h2>
        {props.aside && <p>{props.aside}</p>}
      </header>
      {props.children}
    </section>
  );
}
