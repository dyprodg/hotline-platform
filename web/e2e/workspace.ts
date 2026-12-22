// Helpers for the CRM pages. Personas are picked by role, not by id, so the
// tests hold against the stub and against the real crm-service.
import type { Page } from "@playwright/test";

import { expect } from "./base.ts";

export type RoleLabel = "Level 1" | "Level 2 specialist" | "Supervisor" | "Voice AI, level 1" | "Voice AI, level 2";

/** Acts as the first agent with this role; returns its id. */
export async function actAs(page: Page, role: RoleLabel): Promise<string> {
  const select = page.getByLabel(/^Act as/);
  await expect(select).toBeEnabled();
  const value = await select.evaluate((el, role) => {
    const option = Array.from((el as HTMLSelectElement).options).find((o) => o.text.split(" · ")[1] === role);
    return option?.value ?? "";
  }, role);
  expect(value, `an agent with role ${role}`).not.toBe("");
  await select.selectOption(value);
  return value;
}

/** Acts as a given agent id, when the list has it. */
export async function actAsId(page: Page, id: string): Promise<boolean> {
  const select = page.getByLabel(/^Act as/);
  await expect(select).toBeEnabled();
  const known = await select.evaluate((el, id) => Array.from((el as HTMLSelectElement).options).some((o) => o.value === id), id);
  if (known) await select.selectOption(id);
  return known;
}
