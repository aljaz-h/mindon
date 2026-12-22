import { expect, test } from "@playwright/test";

// The small headless build has no notifications: use the full browser.
test.use({ channel: "chromium" });

test("the service worker shows a push as a notification", async ({ page, context, baseURL }) => {
  await context.grantPermissions(["notifications"], { origin: baseURL });
  await page.goto("/");
  await page.evaluate(async () => {
    await navigator.serviceWorker.register("/sw.js");
    await navigator.serviceWorker.ready;
  });
  // No push service here: hand the worker the event it would get.
  const [worker] = context.serviceWorkers();
  await worker.evaluate(() => {
    const data = JSON.stringify({ title: "api is down", body: "HTTP 502", url: "/incidents", tag: "incident-1" });
    const Push = (globalThis as unknown as { PushEvent: new (type: string, init: { data: string }) => Event }).PushEvent;
    globalThis.dispatchEvent(new Push("push", { data }));
  });
  await expect
    .poll(() => page.evaluate(async () => (await (await navigator.serviceWorker.ready).getNotifications()).map((n) => [n.title, n.body, n.tag, n.data.url])))
    .toEqual([["api is down", "HTTP 502", "incident-1", "/incidents"]]);
});
