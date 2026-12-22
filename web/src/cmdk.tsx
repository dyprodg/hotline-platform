// Lazy Cmd+K / Ctrl+K quick switcher: jump to any allowed page or search a
// HelvetiaTel customer by name, number or city.
import "./cmdk.css";

import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import { crm, type Customer } from "./api/crm.ts";
import { navigate } from "./nav.ts";
import type { Route } from "./routes.ts";

interface Item {
  id: string;
  group: "Pages" | "Customers";
  label: string;
  meta: string;
  href: string;
}

export function Palette({ routes, onClose }: { routes: readonly Route[]; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const closed = useRef(false);
  const [query, setQuery] = useState("");
  const [customers, setCustomers] = useState<Customer[]>([]);
  const [loading, setLoading] = useState(false);
  const [active, setActive] = useState(0);

  const canCRM = routes.some((r) => r.path === "/crm");

  const finish = () => {
    if (closed.current) return;
    closed.current = true;
    onClose();
  };

  useEffect(() => {
    const d = dialog.current;
    if (d && !d.open) {
      if (typeof d.showModal === "function") d.showModal();
      else d.setAttribute("open", "");
    }
    input.current?.focus();
  }, []);

  useEffect(() => {
    if (!canCRM) {
      setCustomers([]);
      return;
    }
    const q = query.trim();
    const abort = new AbortController();
    const timer = setTimeout(
      () => {
        setLoading(true);
        crm
          .searchCustomers(q, 8, { signal: abort.signal })
          .then(
            (page) => {
              if (!abort.signal.aborted) {
                setCustomers(page.items);
                setLoading(false);
              }
            },
            () => {
              if (!abort.signal.aborted) setLoading(false);
            },
          );
      },
      q ? 160 : 0,
    );
    return () => {
      clearTimeout(timer);
      abort.abort();
    };
  }, [query, canCRM]);

  const items = useMemo<Item[]>(() => {
    const needle = query.trim().toLowerCase();
    const pageItems: Item[] = routes
      .filter((r) => !needle || r.label.toLowerCase().includes(needle) || r.title.toLowerCase().includes(needle) || r.path.includes(needle))
      .map((r) => ({ id: `page-${r.path}`, group: "Pages", label: r.title, meta: r.path, href: r.path }));
    const customerItems: Item[] = canCRM
      ? customers.map((c) => ({
          id: `cust-${c.id}`,
          group: "Customers",
          label: c.name,
          meta: `${c.id} · ${c.city}`,
          href: `/crm?customer=${encodeURIComponent(c.id)}`,
        }))
      : [];
    return [...pageItems, ...customerItems];
  }, [routes, customers, query, canCRM]);

  useEffect(() => {
    setActive(0);
  }, [items.length, query]);

  const go = (href: string) => {
    dialog.current?.close?.();
    finish();
    navigate(href);
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "ArrowDown") {
      event.preventDefault();
      if (items.length > 0) setActive((i) => (i + 1) % items.length);
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      if (items.length > 0) setActive((i) => (i - 1 + items.length) % items.length);
    } else if (event.key === "Enter") {
      const target = items[active];
      if (target) {
        event.preventDefault();
        go(target.href);
      }
    }
  };

  const pages = items.filter((i) => i.group === "Pages");
  const custs = items.filter((i) => i.group === "Customers");
  const activeItem = items[active];

  return (
    <dialog
      ref={dialog}
      class="cmdk"
      aria-labelledby="cmdk-title"
      data-testid="cmdk"
      onClose={finish}
      onCancel={(e) => {
        e.preventDefault();
        dialog.current?.close?.();
        finish();
      }}
      onClick={(e) => {
        if (e.target === dialog.current) {
          dialog.current?.close?.();
          finish();
        }
      }}
    >
      <h2 id="cmdk-title" class="visually-hidden">
        Quick switcher
      </h2>
      <div class="cmdk-head">
        <label for="cmdk-input" class="visually-hidden">
          Jump to a page or search customer
        </label>
        <input
          ref={input}
          id="cmdk-input"
          class="cmdk-input"
          type="text"
          role="combobox"
          aria-expanded={items.length > 0}
          aria-autocomplete="list"
          aria-controls="cmdk-listbox"
          aria-activedescendant={activeItem?.id}
          autocomplete="off"
          placeholder="Jump to a page or search customer (name, ID, city)…"
          value={query}
          onInput={(e) => setQuery((e.currentTarget as HTMLInputElement).value)}
          onKeyDown={onKeyDown}
        />
        <button
          type="button"
          class="button button-small"
          onClick={() => {
            dialog.current?.close?.();
            finish();
          }}
        >
          Esc
        </button>
      </div>
      <div class="cmdk-body" tabIndex={0}>
        {items.length > 0 ? (
          <div id="cmdk-listbox" role="listbox" aria-label="Quick switcher results">
            {pages.length > 0 && (
              <div role="group" aria-labelledby="cmdk-group-pages">
                <div id="cmdk-group-pages" class="cmdk-group" role="presentation">
                  Pages
                </div>
                {pages.map((item) => {
                  const idx = items.indexOf(item);
                  return (
                    <div
                      key={item.id}
                      id={item.id}
                      role="option"
                      aria-selected={idx === active}
                      class={idx === active ? "cmdk-item cmdk-item-active" : "cmdk-item"}
                      onMouseEnter={() => setActive(idx)}
                      onClick={() => go(item.href)}
                    >
                      <span>{item.label}</span>
                      <span class="cmdk-item-meta">{item.meta}</span>
                    </div>
                  );
                })}
              </div>
            )}
            {custs.length > 0 && (
              <div role="group" aria-labelledby="cmdk-group-customers">
                <div id="cmdk-group-customers" class="cmdk-group" role="presentation">
                  Customers {loading ? "· updating…" : ""}
                </div>
                {custs.map((item) => {
                  const idx = items.indexOf(item);
                  return (
                    <div
                      key={item.id}
                      id={item.id}
                      role="option"
                      aria-selected={idx === active}
                      class={idx === active ? "cmdk-item cmdk-item-active" : "cmdk-item"}
                      onMouseEnter={() => setActive(idx)}
                      onClick={() => go(item.href)}
                    >
                      <span>{item.label}</span>
                      <span class="cmdk-item-meta">{item.meta}</span>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        ) : (
          <p id="cmdk-listbox" class="cmdk-empty" role="status">
            {loading ? "Searching…" : "No matching page or customer."}
          </p>
        )}
      </div>
      <div class="cmdk-foot">
        <span>↑↓ navigate · Enter open · Esc close</span>
        <span>⌘K / Ctrl+K</span>
      </div>
    </dialog>
  );
}
