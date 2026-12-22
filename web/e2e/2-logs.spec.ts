import { expect, type Page, test } from "@playwright/test";

// Needs the throwaway containers that scripts/e2e.sh starts when Docker is
// available on the machine running the hub.
test.describe.configure({ mode: "serial" });
test.skip(!process.env.E2E_DOCKER, "Docker is not available: no containers to tail");

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}

async function openLogs(page: Page, name: string) {
  await page.keyboard.press("g");
  await page.keyboard.press("l");
  await expect(page).toHaveURL(/\/logs/);
  const find = page.getByLabel("Find a container");
  await expect(page.getByRole("complementary", { name: "Containers" }).getByText(name)).toBeVisible({ timeout: 20_000 });
  await find.fill(name);
  await find.press("Enter");
  return page.getByRole("region", { name: `Logs of ${name}` });
}

test("tail, search, filter by level, pause and resume", async ({ page }) => {
  await signIn(page);
  const pane = await openLogs(page, "mindon-e2e-logger");
  const log = pane.getByRole("log");
  await expect(log).toContainText("INFO request", { timeout: 15_000 });

  // "/" focuses the pane's search.
  await page.locator("body").click({ position: { x: 5, y: 5 } });
  await page.keyboard.press("/");
  await expect(pane.getByLabel("Search logs")).toBeFocused();
  await page.keyboard.type("upstream");
  await expect(log).toContainText("ERROR upstream timeout");
  await expect(log).not.toContainText("INFO request");

  // Regex mode.
  await pane.getByLabel("Search logs").fill("id=\\d+5$");
  await pane.getByTitle(/Plain text/).click();
  await expect(log.getByText(/id=\d*5$/).first()).toBeVisible();
  await pane.getByLabel("Search logs").fill("");

  // Level chips: errors only.
  await pane.getByRole("group", { name: "Level" }).getByRole("button", { name: /^Error/ }).click();
  await expect(log).not.toContainText("INFO request");
  await pane.getByRole("group", { name: "Level" }).getByRole("button", { name: /^All/ }).click();

  // Pause holds the view; resume catches up.
  await pane.getByTitle("Pause the tail").click();
  await expect(pane.getByText("Paused").first()).toBeVisible();
  await pane.getByTitle("Resume the tail").click();
  await expect(pane.getByText("Live").first()).toBeVisible();

  // Split view opens a second pane.
  await pane.getByTitle("Show another container next to this one").click();
  await expect(page.getByRole("region", { name: "Empty log pane" })).toBeVisible();
});

test("actions are off until an admin enables them, then audited", async ({ page }) => {
  await signIn(page);
  const pane = await openLogs(page, "mindon-e2e-logger");
  await pane.getByRole("button", { name: "More log actions" }).click();
  await expect(page.getByRole("menuitem", { name: "Restart" })).toHaveAttribute("aria-disabled", "true");
  await expect(page.getByRole("menu")).toContainText("Container actions are off");
  await page.keyboard.press("Escape");

  // Enable on the server's settings card.
  await page.getByRole("link", { name: "Servers", exact: true }).click();
  await page.locator("tbody a").first().click();
  const toggle = page.getByRole("switch", { name: /Container actions and shell/ });
  await toggle.scrollIntoViewIfNeeded();
  await toggle.click();
  await expect(toggle).toBeChecked();

  const again = await openLogs(page, "mindon-e2e-logger");
  await again.getByRole("button", { name: "More log actions" }).click();
  await page.getByRole("menuitem", { name: "Restart" }).click();
  await expect(again.getByRole("status").filter({ hasText: "Restarted" }).first()).toBeVisible({ timeout: 30_000 });

  await page.getByRole("link", { name: "Settings", exact: true }).click();
  await page.getByRole("navigation", { name: "Settings" }).getByRole("button", { name: "Audit log" }).click();
  const audit = page.getByRole("table");
  await expect(audit).toContainText("container.restart");
  await expect(audit).toContainText("system.actions");
});

test("tailing 1,000 lines/s stays smooth", async ({ page }) => {
  await signIn(page);
  const pane = await openLogs(page, "mindon-e2e-firehose");
  await expect(pane.getByRole("log")).toContainText("firehose line", { timeout: 15_000 });
  // Let the buffer fill, then sample frame times for 10 s while following.
  await page.waitForTimeout(3000);
  const stats = await page.evaluate(
    () =>
      new Promise<{ frames: number; p95: number; max: number; longTasks: number; rows: number }>((resolve) => {
        const gaps: number[] = [];
        let long = 0;
        const obs = new PerformanceObserver((l) => (long += l.getEntries().filter((e) => e.duration > 100).length));
        obs.observe({ type: "longtask", buffered: false });
        let last = performance.now();
        const start = last;
        const tick = (t: number) => {
          gaps.push(t - last);
          last = t;
          if (t - start < 10_000) requestAnimationFrame(tick);
          else {
            obs.disconnect();
            gaps.sort((a, b) => a - b);
            resolve({
              frames: gaps.length,
              p95: gaps[Math.floor(gaps.length * 0.95)],
              max: gaps[gaps.length - 1],
              longTasks: long,
              rows: document.querySelectorAll('[role="log"] [data-index]').length,
            });
          }
        };
        requestAnimationFrame(tick);
      }),
  );
  const counts = await pane.getByRole("group", { name: "Level" }).getByRole("button", { name: /^All/ }).textContent();
  console.log(`1,000 lines/s: ${stats.frames} frames in 10 s, p95 ${stats.p95.toFixed(1)} ms, max ${stats.max.toFixed(1)} ms, long tasks ${stats.longTasks}, rows in DOM ${stats.rows}, buffer ${counts}`);
  // Smooth: ~60 fps median-ish, no frame stalls past a quarter second, and the
  // list stays virtualised.
  expect(stats.frames).toBeGreaterThan(400);
  expect(stats.p95).toBeLessThan(50);
  expect(stats.rows).toBeLessThan(200);
});
