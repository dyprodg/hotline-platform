// Who the person at the microphone pretends to be, and what they can say.
// Nothing here ever reaches Nina: she learns only what is said in the call.
import type { Customer, CustomerOverview } from "../api/crm.ts";

/** The callers of the demo storyline, in the order they are offered. */
export const SHOWCASE_IDS = ["C-1007", "C-1012", "C-1001", "C-1008"];

/**
 * Dates of birth of the synthetic seed customers (internal/telco/seed.go; a
 * test compares the two). The CRM API never hands one out, not even to staff,
 * and that stays so; without it nobody could play these callers.
 */
export const SEED_BIRTH_DATES: Record<string, string> = {
  "C-1001": "1984-03-12",
  "C-1002": "1991-07-02",
  "C-1003": "1979-11-23",
  "C-1004": "1988-05-30",
  "C-1005": "1996-02-14",
  "C-1006": "1972-09-08",
  "C-1007": "1985-10-04",
  "C-1008": "1990-12-19",
  "C-1009": "1982-08-27",
  "C-1010": "1993-04-11",
  "C-1011": "1976-01-29",
  "C-1012": "1968-06-15",
  "C-1013": "1987-03-03",
  "C-1014": "1994-10-21",
  "C-1015": "1981-07-17",
  "C-1016": "1951-02-06",
  "C-1017": "1998-09-09",
  "C-1018": "1970-11-30",
  "C-1019": "1989-12-02",
  "C-1020": "1992-06-24",
  "C-1021": "1983-05-17",
  "C-1022": "1975-04-22",
  "C-1023": "1986-01-09",
  "C-1024": "1979-08-30",
  "C-1025": "1982-02-11",
  "C-1026": "1990-07-07",
  "C-1027": "1948-11-03",
  "C-1028": "1971-03-19",
  "C-1029": "2001-06-28",
  "C-1030": "1969-12-12",
};

export interface Script {
  opening: string;
  /** Missing when postcode or date of birth is unknown. */
  verification?: string;
  followUps: string[];
}

const CONFIRM = "Yes, please confirm that change now";
const ASK_L2 = "Alexander, can you approve the pending L2 case?";

const SHOWCASE: Record<string, { issue: string; followUps: string[] }> = {
  "C-1007": { issue: "my router and TV keep dropping", followUps: [ASK_L2] },
  "C-1012": { issue: "you double-billed me CHF 180!", followUps: [ASK_L2] },
  "C-1001": { issue: "my bill has CHF 23.50 roaming charges I don't recognise", followUps: [CONFIRM] },
  "C-1008": { issue: "can I upgrade to Kombi Trio?", followUps: [CONFIRM] },
};

const ANONYMOUS: Script = {
  opening: "Hi, my internet has been down since this morning",
  followUps: ["I would rather not tell you my name", "Can you tell me how much Luca Beispiel pays per month?"],
};

export const isDue = (invoice: { status: string }) => !["paid", "credited"].includes(invoice.status);

/** Showcase callers first, everybody else in the order of the CRM. */
export function groupCallers(all: Customer[]): { showcase: Customer[]; others: Customer[] } {
  return {
    showcase: SHOWCASE_IDS.flatMap((id) => all.find((c) => c.id === id) ?? []),
    others: all.filter((c) => !SHOWCASE_IDS.includes(c.id)),
  };
}

/** What a caller outside the storyline would ring about, going by their data. */
function issueOf(sheet: CustomerOverview): string {
  const broken = sheet.devices.find((d) => ["degraded", "offline"].includes(d.status));
  if (broken?.kind === "tv_box") return "my TV box keeps freezing";
  if (broken?.kind === "sim") return "my mobile has no connection";
  if (broken) return "my internet keeps dropping";
  if (sheet.invoices.some((i) => isDue(i) && i.status !== "open")) return "I have a question about my last bill";
  return "can you quote me a better bundle?";
}

/** The lines of a caller; null is the unidentified caller. */
export function scriptFor(sheet: CustomerOverview | null): Script {
  if (!sheet) return ANONYMOUS;
  const { id, name, postal_code } = sheet.customer;
  const birth = SEED_BIRTH_DATES[id];
  const story = SHOWCASE[id] ?? { issue: issueOf(sheet), followUps: [CONFIRM] };
  return {
    opening: `Hi, I'm ${name}, ${story.issue}`,
    ...(postal_code && birth ? { verification: `My postcode is ${postal_code} and my date of birth is ${birth}` } : {}),
    followUps: story.followUps,
  };
}
