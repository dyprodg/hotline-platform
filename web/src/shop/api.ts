// The storefront and customer clients. They talk to /api/v1/shop/* and
// /api/v1/customer/* only: wallboard-api's customer realm, never the staff
// API. The types mirror internal/app/crm/mod_storefront.go.

export class ApiError extends Error {
  readonly status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function send<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const init: RequestInit = { method, credentials: "same-origin", headers: { Accept: "application/json" } };
  if (body !== undefined) {
    init.body = JSON.stringify(body);
    init.headers = { Accept: "application/json", "Content-Type": "application/json" };
  }
  if (signal) init.signal = signal;
  const res = await fetch(path, init);
  const text = await res.text();
  let data: unknown = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = null;
  }
  if (!res.ok) {
    const msg = (data as { error?: string } | null)?.error ?? `HTTP ${res.status}`;
    throw new ApiError(res.status, msg);
  }
  return data as T;
}

export const getJSON = <T>(path: string, signal?: AbortSignal) => send<T>("GET", path, undefined, signal);
export const postJSON = <T>(path: string, body: unknown, signal?: AbortSignal) => send<T>("POST", path, body, signal);

export type Kind = "mobile" | "internet" | "tv" | "landline" | "addon" | "hardware";

export interface Product {
  code: string;
  name: string;
  kind: Kind;
  contract_kind: Kind;
  monthly_rappen: number;
  one_off_rappen: number;
  includes?: string;
  description: string;
  min_term_months: number;
  notice_days: number;
  active: boolean;
}

export interface Bundle {
  code: string;
  name: string;
  discount_rappen: number;
  free_hardware?: string;
  requires: Kind[];
  any_of?: Kind[];
}

export interface Catalog {
  products: Product[];
  bundles: Bundle[];
  family_discount_percent: number;
  vat_rate_bps: number;
  catalog_version: string;
}

export interface QuoteLine {
  label: string;
  monthly_rappen: number;
}

export interface Coverage {
  postal_code: string;
  city: string;
  fiber_10g: boolean;
  fiber_1g: boolean;
  home_5g: boolean;
  max_down_mbit: number;
  recommended_product: string;
  note: string;
}

export interface Quote {
  lines: QuoteLine[];
  bundle: string;
  bundle_name?: string;
  list_rappen: number;
  monthly_rappen: number;
  monthly_vat_rappen: number;
  one_off_rappen: number;
  one_off_vat_rappen: number;
  savings_rappen: number;
  vat_rate_bps: number;
  vat_included: boolean;
  next_bundle_hint?: {
    bundle: string;
    bundle_name: string;
    add_product: string;
    add_product_name: string;
    add_monthly_rappen: number;
    extra_savings_rappen: number;
  };
  coverage?: Coverage;
  unavailable?: string[];
  catalog_version: string;
}

export interface CoverageView extends Coverage {
  region: string;
  products: string[];
}

export type State = "operational" | "degraded" | "outage";

export interface RegionStatus {
  code: string;
  name: string;
  state: State;
  site_up: boolean;
  services: { kind: string; state: State }[];
}

export interface NetworkStatus {
  updated_at: string;
  state: State;
  calls_waiting: number;
  regions: RegionStatus[];
  incidents: { id: string; title: string; state: State; regions: string[]; services: string[] }[];
}

export interface Triage {
  category: string;
  intent: string;
  language: string;
  sentiment: string;
  confidence: number;
  summary: string;
  deflection?: string;
}

export interface OrderResult {
  order_id: string;
  customer_id: string;
  login: string;
  email: string;
  status: string;
  bundle: string;
  monthly_rappen: number;
  monthly_vat_rappen: number;
  invoice_id: string;
  ticket_id: string;
  price_changed: boolean;
}

export const shop = {
  catalog: () => getJSON<Catalog>("/api/v1/shop/catalog"),
  quote: (products: string[], postal_code: string, signal?: AbortSignal) =>
    postJSON<Quote>("/api/v1/shop/quote", postal_code ? { products, postal_code } : { products }, signal),
  coverage: (plz: string) => getJSON<CoverageView>(`/api/v1/shop/coverage?plz=${encodeURIComponent(plz)}`),
  status: () => getJSON<NetworkStatus>("/api/v1/shop/status"),
  triage: (body: { subject: string; body: string; postal_code?: string }, signal?: AbortSignal) =>
    postJSON<Triage>("/api/v1/shop/triage", body, signal),
  contact: (body: Record<string, string>) =>
    postJSON<{ ticket_id: string; status: string; triage: Triage }>("/api/v1/shop/contact", body),
  order: (body: Record<string, unknown>) => postJSON<OrderResult>("/api/v1/shop/orders", body),
};
