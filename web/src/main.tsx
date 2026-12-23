import { render } from "preact";

import { App } from "./app.tsx";
import { applyTheme, kioskAsked } from "./shell/theme.ts";
import "./tokens.css";
import "./style.css";
import "./workspace.css";
import "./shell/shell.css";
import "./wallboard/wallboard.css";

// Before the first paint, so a chosen theme never flashes the other one.
applyTheme(kioskAsked());
const root = document.getElementById("app");
if (root) render(<App />, root);
