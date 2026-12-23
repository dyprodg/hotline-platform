// Entry of the public deploy board /deploy. main.tsx loads this chunk
// instead of the control room's shell, so the board costs the shell almost
// nothing and never renders a staff page.
import { render } from "preact";

const html = document.documentElement;
html.lang = "en";
html.dataset["theme"] = "dark";
html.dataset["realm"] = "deploy";
document.title = "Live rollout · Hotline Platform";

const root = document.getElementById("app");
void import("./index.tsx").then(({ Page }) => {
  if (root) render(<Page />, root);
});
