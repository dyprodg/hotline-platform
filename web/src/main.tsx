import { render } from "preact";

import { App } from "./app.tsx";
import { applyTheme, kioskAsked } from "./shell/theme.ts";
import "./tokens.css";
import "./style.css";
import "./workspace.css";
import "./shell/shell.css";
import "./wallboard/wallboard.css";

// The public storefront and the customer portal (v5) are their own chunk:
// the control room's shell never renders there.
if (/^\/(helvetiatel|portal\/(login|konto))/.test(location.pathname)) void import("./shop/boot.tsx");
// The public deploy board: its own chunk as well.
else if (location.pathname === "/deploy") void import("./deploy/boot.tsx");
// The agent edu suite: a site of its own behind the staff login.
else if (/^\/edu(\/|$)/.test(location.pathname)) void import("./edu/boot.tsx");
else {
  // Before the first paint, so a chosen theme never flashes the other one.
  applyTheme(kioskAsked());
  const root = document.getElementById("app");
  if (root) render(<App />, root);
}
