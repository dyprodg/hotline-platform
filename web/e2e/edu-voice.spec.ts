// Live voice on /edu/desk in a real browser: real headers, a synthetic
// microphone and real audio playback. ElevenLabs and the signed URL are
// played by the test, so no call costs anything.
import AxeBuilder from "@axe-core/playwright";
import type { WebSocketRoute } from "@playwright/test";

import { expect, test } from "./base.ts";

test.use({ launchOptions: { args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream"] } });

test("the learner speaks with the caller, pauses and hangs up", async ({ page }, info) => {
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
      say({ type: "agent_response", agent_response_event: { agent_response: "Hello, my screen is black.", event_id: 1 } });
      // Two seconds of a quiet tone.
      const tone = Buffer.alloc(64_000);
      for (let i = 0; i < 32_000; i++) tone.writeInt16LE(Math.round(800 * Math.sin(i / 6)), i * 2);
      say({ type: "audio", audio_event: { audio_base_64: tone.toString("base64"), event_id: 1 } });
    });
  });

  await page.goto("/edu/desk");
  await page.getByRole("radio", { name: /TV Box/ }).check();
  await page.getByLabel("Language").selectOption("en");
  await page.getByRole("button", { name: "Live Voice (ElevenLabs)" }).click();
  await page.getByRole("button", { name: "Answer the call" }).click();

  const bar = page.getByTestId("edu-voice");
  await expect(bar).toHaveAttribute("data-state", "speaking");
  await expect(page.getByRole("log")).toContainText("my screen is black");
  await expect(bar).toHaveAttribute("data-state", "listening"); // the tone has been played
  await expect.poll(() => chunks).toBeGreaterThan(5);
  server!.send(JSON.stringify({ type: "user_transcript", user_transcription_event: { user_transcript: "Good morning, how can I help?", event_id: 2 } }));
  await expect(page.getByRole("log")).toContainText("how can I help");
  expect((await new AxeBuilder({ page }).analyze()).violations.map((v) => v.id)).toEqual([]);
  await page.screenshot({ fullPage: true, path: info.outputPath("live.png") });

  await page.getByRole("button", { name: /Pause & Learn/ }).click();
  await expect(bar).toHaveAttribute("data-state", "hold");
  await page.waitForTimeout(300);
  const before = chunks;
  await page.waitForTimeout(700);
  expect(chunks).toBe(before);
  await page.getByRole("button", { name: /Resume without the quiz/ }).click();
  await expect.poll(() => chunks).toBeGreaterThan(before);

  await page.getByRole("button", { name: "Hang up and show my score" }).click();
  await expect(page.getByTestId("edu-scorecard")).toBeVisible();
  expect(messages.map((m) => m["type"])).toContain("contextual_update");
});
