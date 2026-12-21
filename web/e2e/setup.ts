import { execFileSync } from "node:child_process";

/** Lets Go compute the figures the browser has to reproduce. */
export default function setup() {
  execFileSync("node", ["scripts/assets.ts", "--fixtures"], { stdio: "inherit" });
}
