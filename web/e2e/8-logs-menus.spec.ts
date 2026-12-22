import { expect, type Page, test } from "@playwright/test";

// The log pane's time range and filter menu, the ⋮ menu (inspect, pin,
// clear) and multi-level filters, against the throwaway logger container.
test.skip(!process.env.E2E_DOCKER, "Docker is not available: no containers to tail");

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}

test("log menus: range, levels, inspect, pin, clear", async ({ page }) => {
  await signIn(page);
  await page.goto("/logs");
  const list = page.getByRole("complementary", { name: "Containers" });
  await list.getByLabel("Find a container").fill("mindon-e2e-logger");
  await list.getByRole("button", { name: /mindon-e2e-logger/ }).first().click();
  const pane = page.getByRole("region", { name: /Logs of mindon-e2e-logger/ });
  await expect(pane.getByText(/INFO request \d+ served/).first()).toBeVisible({ timeout: 20_000 });

  // Last 15 minutes: the tail from then on.
  await pane.getByRole("button", { name: "Time range and filters" }).click();
  await page.getByRole("menuitem", { name: "Last 15 minutes" }).click();
  await expect(pane.getByRole("button", { name: "Time range and filters" })).toContainText("15 min");
  await expect(pane.getByText(/since \d/)).toBeVisible();

  // Several levels at once: Error alone, then Info added.
  const levels = pane.getByRole("group", { name: "Level" });
  await levels.getByRole("button", { name: /^Error/ }).click();
  await expect(pane.locator("[role=log]").getByText(/INFO request/)).toHaveCount(0);
  await expect(pane.getByText(/Showing error only/)).toBeVisible();
  await levels.getByRole("button", { name: /^Info/ }).click();
  await expect(pane.locator("[role=log]").getByText(/INFO request/).first()).toBeVisible();
  await levels.getByRole("button", { name: /^All/ }).click();

  // Inspect: the container's real docker inspect.
  await pane.getByRole("button", { name: "More log actions" }).click();
  await page.getByRole("menuitem", { name: /Inspect/ }).click();
  const dialog = page.getByRole("dialog", { name: /Inspect mindon-e2e-logger/ });
  await expect(dialog).toContainText('"Image": "alpine:3.20"');
  await page.keyboard.press("Escape");

  // P pins it to the top of the list (shown when not searching);
  // Ctrl+Shift+L clears the screen.
  await list.getByLabel("Find a container").fill("");
  await pane.locator("[role=log]").click();
  await page.keyboard.press("p");
  await expect(list.getByText("Pinned")).toBeVisible();
  await page.keyboard.press("Control+Shift+L");
  await expect(pane.getByText(/Cleared/)).toBeVisible();
  await page.keyboard.press("p");
  await expect(list.getByText("Pinned")).toHaveCount(0);

  // Single keys can be turned off; the menu then stops listing them.
  await page.goto("/settings?tab=viewer");
  await page.getByRole("switch", { name: /Single-key shortcuts/ }).click();
  await page.goBack();
  await expect(pane.getByText(/INFO request \d+ served/).first()).toBeVisible({ timeout: 20_000 });
  await pane.locator("[role=log]").click();
  await page.keyboard.press("p");
  await expect(list.getByText("Pinned")).toHaveCount(0);
});
