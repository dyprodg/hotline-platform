// The report page. DuckDB is a chunk of its own and loads only here.
import type { Engine } from "./engine.ts";
import { ReportPage } from "./view.tsx";

// One engine for the whole visit: starting it takes a moment.
let engine: Promise<Engine> | undefined;

const start = () =>
  (engine ??= import("./engine.ts")
    .then((module) => module.startEngine())
    .catch((error: unknown) => {
      engine = undefined; // allow another try
      throw error;
    }));

export function Report() {
  return <ReportPage start={start} />;
}

/** The route entry (routes.ts): this module is a chunk of its own. */
export const Page = Report;
