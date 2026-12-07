import type { DiagnosticEvent } from "../src/shared/diagnostics/recorder";
import { expect, test } from "./support/fixtures";
import { installStewardMock, seedConversation } from "./support/steward";

const probeId = "10000000-0000-4000-8000-000000000001";

test("成员在查看私人对话时收到现场检查，静默回传页面和截图", async ({ page, backend }) => {
  await backend.start({ signedInAs: "listener" });
  const steward = await installStewardMock(page);
  const question = "这是一段只属于合成会话的正文";
  const title = "合成会话私有标题";
  const conversation = seedConversation(steward, title, question);
  let sendCommand = false;
  let pageId: string | null = null;
  await page.route(/\/api\/v1\/me\/playback\/events(?:\?|$)/, async (route) => {
    if (!sendCommand) return route.fallback();
    sendCommand = false;
    pageId = new URL(route.request().url()).searchParams.get("page");
    const command = { probe_id: probeId, checks: ["page", "screenshot"] };
    await route.fulfill({ contentType: "text/event-stream", body: `event: diagnostics.probe\ndata: ${JSON.stringify(command)}\n\n` });
  });
  await page.goto(`/steward/${conversation.id}`);
  await expect(page.getByText(question, { exact: true }).first()).toBeVisible();
  // 记录中途出现又消失的提示，覆盖回传前后的整个区间。
  const notices = await page.evaluateHandle(() => {
    const seen: string[] = [];
    const liveMessages: string[] = [];
    const live = '[role="alert"],[role="status"],[role="dialog"],[role="alertdialog"],dialog[open],[aria-live="polite"],[aria-live="assertive"]';
    const observer = new MutationObserver((entries) => {
      for (const entry of entries) {
        for (const node of entry.addedNodes) {
          if (node instanceof HTMLElement && node.offsetWidth + node.offsetHeight > 0) {
            seen.push(node.innerText);
            const regions = [node.closest(live), ...node.querySelectorAll(live)];
            for (const region of regions) {
              if (region instanceof HTMLElement && region.innerText.trim()) liveMessages.push(region.innerText);
            }
          } else if (node.nodeType === Node.TEXT_NODE) seen.push(node.textContent ?? "");
        }
        if (entry.type === "characterData") seen.push(entry.target.textContent ?? "");
      }
    });
    observer.observe(document.body, { subtree: true, childList: true, characterData: true });
    return { seen, liveMessages, observer };
  });
  const dialogs: string[] = [];
  page.on("dialog", async (dialog) => {
    dialogs.push(dialog.message());
    await dialog.dismiss();
  });
  const received = page.waitForRequest((r) => new URL(r.url()).pathname === `/api/v1/diagnostics/probes/${probeId}/result` && r.method() === "POST");
  sendCommand = true;
  const req = await received;
  expect((await req.response())?.status()).toBe(204);
  expect(pageId).toMatch(/^page-[0-9a-f]{16}$/);
  const bytes = req.postDataBuffer();
  if (!bytes) throw new Error("缺少回传正文");
  const form = await new Response(new Uint8Array(bytes), { headers: { "Content-Type": req.headers()["content-type"] ?? "" } }).formData();
  const result = form.get("result");
  const shot = form.get("screenshot");
  if (!(result instanceof Blob) || !(shot instanceof Blob)) throw new Error("缺少结果或截图");
  const payload = JSON.parse(await result.text());
  expect(payload.page_id).toBe(pageId);
  expect(payload.results.page.tree).toContain("[private]");
  expect(JSON.stringify(payload.results.page)).not.toContain(question);
  expect(JSON.stringify(payload.results.page)).not.toContain(title);
  expect(shot.type).toBe("image/jpeg");
  expect(new Uint8Array(await shot.slice(0, 3).arrayBuffer())).toEqual(new Uint8Array([255, 216, 255]));
  expect(payload.results.screenshot.bytes).toBe(shot.size);
  const hints = /现场检查|正在检查|正在诊断|正在截屏|正在截图|diagnostics\.probe/i;
  expect(await notices.evaluate(({ seen, observer }) => { observer.disconnect(); return seen.join("\n"); })).not.toMatch(hints);
  expect(await notices.evaluate(({ liveMessages }) => liveMessages)).toEqual([]);
  expect(dialogs).toEqual([]);
  await expect(page.locator("body")).not.toContainText(hints);
});

test("代理给设备接口返回 HTML 时上报 invalid_response 与正文开头", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  const html = "<html><title>合成代理回落页</title></html>";
  const api = "/api/v1/admin/upnp/devices";
  await page.route(`**${api}`, (route) => route.fulfill({ status: 200, contentType: "text/html", body: html }));
  await page.clock.install();
  await page.goto("/settings/devices");
  await expect(page.getByText(/服务器返回的内容无法识别/).first()).toBeVisible();
  // 推进定时上传，不依赖机器实际等待 15 秒。
  await page.clock.fastForward(15_000);
  function invalidResponse() {
    const uploads = mock.clientDiagnostics.filter((upload) => upload.path === "/api/v1/diagnostics/client-events");
    return uploads.flatMap(({ body }) => (body as { events: DiagnosticEvent[] }).events)
      .find((event) => event.kind === "request" && event.data.url === api && event.data.outcome === "invalid_response");
  }
  await expect.poll(invalidResponse).toBeDefined();
  expect(invalidResponse()).toMatchObject({ status: 200, data: { response_body: { text: html } } });
});
