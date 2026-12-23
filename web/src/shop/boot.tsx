// Entry of the customer realm (v5): the storefront /helvetiatel and the
// customer portal /portal/login, /portal/konto. main.tsx loads this chunk
// instead of the control room, so no staff page is rendered here; each of
// the two sites is a chunk of its own again.
import type { FunctionComponent } from "preact";
import { render } from "preact";

import "./ht.css";

const portal = location.pathname.startsWith("/portal/");
const html = document.documentElement;
html.lang = "de-CH";
html.dataset["realm"] = "ht";
// Never indexed, so the fictional company is never mistaken for a real one.
// wallboard-api also sends X-Robots-Tag: noindex for these pages.
const robots = document.createElement("meta");
robots.name = "robots";
robots.content = "noindex, nofollow";
document.head.append(robots);
document.title = portal ? "Kundenportal · HelvetiaTel (fiktive Demo)" : "HelvetiaTel · fiktive Demo-Firma";

const root = document.getElementById("app");
const load: Promise<{ Page: FunctionComponent }> = portal ? import("../customer/index.tsx") : import("./index.tsx");
void load.then(({ Page }) => {
  if (root) render(<Page />, root);
});
