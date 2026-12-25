// Entry of the agent edu suite: /edu, /edu/desk, /edu/quests, /edu/studio.
// main.tsx loads this chunk instead of the control room's shell, so the
// suite costs the shell almost nothing. wallboard-api keeps the pages behind
// the staff login; an expired session sends the browser there (api.ts).
import { render } from "preact";

const html = document.documentElement;
html.lang = "en";
html.dataset["theme"] = "dark";
html.dataset["realm"] = "edu";

const root = document.getElementById("app");
void import("./index.tsx").then(({ Page }) => {
  if (root) render(<Page />, root);
});
