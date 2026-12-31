// /voice in a real browser with the real CRM: the caller's private notes,
// Customer 360 that opens only after the verification, and live voice with a
// synthetic microphone. ElevenLabs and the signed URL are played by the test,
// so no call costs anything.
import AxeBuilder from "@axe-core/playwright";
import type { WebSocketRoute } from "@playwright/test";

import { expect, test } from "./base.ts";

test.use({ launchOptions: { args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream"] } });

const REPLY = "My postcode is 6900 and my date of birth is 1985-10-04";

test("a caller from the CRM is verified with the cheat-sheet", async ({ page }, info) => {
  await page.goto("/voice");
  const sheet = page.getByTestId("voice-cheat-sheet");
  const c360 = page.getByTestId("voice-customer-360");
  await expect(page.getByLabel("Call as…")).toHaveValue("C-1007");
  await expect(sheet).toContainText("1985-10-04");
  await page.getByRole("button", { name: "Start Live Call" }).click();
  await sheet.getByRole("button", { name: "Send opening line" }).click();
  await expect(page.getByTestId("voice-transcript")).toContainText("your date of birth");
  await expect(c360).toContainText("Waiting for customer identification");
  expect((await new AxeBuilder({ page }).analyze()).violations.flatMap((v) => v.nodes.map((n) => `${v.id}: ${n.target} ${n.any[0]?.message ?? ""}`))).toEqual([]);
  await page.screenshot({ fullPage: true, path: info.outputPath("sim.png") });
  await page.getByRole("button", { name: REPLY }).click();
  await expect(c360).toContainText("Luca Beispiel · C-1007");
  await expect(page.getByTestId("warm-transfer-banner")).toBeVisible();
});

test("the caller speaks with Nina and hangs up", async ({ page }, info) => {
  await page.route("**/api/v1/voice/signed-url", (route) =>
    route.fulfill({ json: { mode: "live_elevenlabs", allowed: true, signed_url: "wss://api.elevenlabs.io/v1/convai/conversation?token=e2e", max_call_secs: 300 } }),
  );
  let server: WebSocketRoute | undefined;
  let chunks = 0;
  const messages: Record<string, unknown>[] = [];
  await page.routeWebSocket(/api\.elevenlabs\.io/, (ws) => {
    server = ws;
    ws.onMessage((data) => {
      const message = JSON.parse(String(data)) as Record<string, unknown>;
      if ("user_audio_chunk" in message) chunks++;
      else messages.push(message);
      if (message["type"] !== "conversation_initiation_client_data") return;
      const say = (body: object) => ws.send(JSON.stringify(body));
      say({ type: "conversation_initiation_metadata", conversation_initiation_metadata_event: { conversation_id: "c", agent_output_audio_format: "pcm_16000", user_input_audio_format: "pcm_16000" } });
      say({ type: "agent_response", agent_response_event: { agent_response: "Grüezi, how can I help?", event_id: 1 } });
      // Two seconds of a quiet tone.
      const tone = Buffer.alloc(64_000);
      for (let i = 0; i < 32_000; i++) tone.writeInt16LE(Math.round(800 * Math.sin(i / 6)), i * 2);
      say({ type: "audio", audio_event: { audio_base_64: tone.toString("base64"), event_id: 1 } });
    });
  });

  await page.goto("/voice");
  await expect(page.getByTestId("voice-cheat-sheet")).toContainText("6900");
  await page.getByRole("button", { name: "Live Voice (Audio)" }).click();
  await page.getByRole("button", { name: "Start Live Call" }).click();
  const bar = page.getByTestId("voice-live");
  await expect(bar).toHaveAttribute("data-state", "speaking");
  await expect(bar).toHaveAttribute("data-state", /listening|hearing/); // the tone has been played
  await expect.poll(() => chunks).toBeGreaterThan(5);
  server!.send(JSON.stringify({ type: "user_transcript", user_transcription_event: { user_transcript: "My router is down", event_id: 2 } }));
  await expect(page.getByTestId("voice-transcript")).toContainText("My router is down");
  await page.getByRole("button", { name: REPLY }).click();
  await expect.poll(() => messages.map((m) => m["type"])).toEqual(["conversation_initiation_client_data", "user_message"]);
  expect((await new AxeBuilder({ page }).analyze()).violations.flatMap((v) => v.nodes.map((n) => `${v.id}: ${n.target} ${n.any[0]?.message ?? ""}`))).toEqual([]);
  await page.screenshot({ fullPage: true, path: info.outputPath("live.png") });

  await page.getByRole("button", { name: "Mute", exact: true }).click();
  await expect(bar).toHaveAttribute("data-state", "muted");
  await page.waitForTimeout(300);
  const before = chunks;
  await page.waitForTimeout(700);
  expect(chunks).toBe(before);

  await page.getByRole("button", { name: "Hang Up" }).click();
  await expect(bar).toBeHidden();
  await expect(page.getByRole("button", { name: "Start Live Call" })).toBeVisible();
});
