import { expect, type Page, test } from "@playwright/test";

// Phase 6: the start page (groups, tiles, bundled icons, public view that
// renders with no internet), image update settings and private registries.

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}

test("start page: group, tile with a bundled icon, public view offline", async ({ page, browser }) => {
  await signIn(page);
  // The start page is part of the dashboard; old /start links land there.
  await page.goto("/start");
  await expect(page).toHaveURL(/\/$/);
  await expect(page.getByRole("heading", { name: "Services" })).toBeVisible();
  await page.getByRole("button", { name: "Add services" }).click();

  await page.getByLabel("New group").fill("Media");
  await page.getByRole("button", { name: "Add group" }).click();
  await expect(page.getByRole("heading", { name: "Media" })).toBeVisible();

  await page.getByRole("button", { name: "Add tile" }).last().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Jellyfin");
  await dialog.getByLabel("Link").fill("http://192.168.1.30:8096");
  await dialog.getByLabel("Description").fill("Movies and shows");
  await dialog.getByLabel("Search bundled icons").fill("jellyfin");
  await dialog.getByRole("option", { name: "Jellyfin" }).click();
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);

  await page.getByRole("switch", { name: /Public view/ }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("status").getByText("Saved")).toBeVisible();
  await page.getByRole("button", { name: "Done" }).click();
  await expect(page.getByRole("link", { name: /Jellyfin.*Movies and shows/ })).toHaveAttribute("href", "http://192.168.1.30:8096");

  // Anyone can open /home; nothing is fetched from outside the hub.
  const ctx = await browser.newContext();
  const external: string[] = [];
  const base = new URL(page.url()).origin;
  await ctx.route("**/*", (r) => (r.request().url().startsWith(base) ? r.continue() : (external.push(r.request().url()), r.abort())));
  const anon = await ctx.newPage();
  await anon.goto(base + "/home");
  await expect(anon.getByRole("heading", { name: "Media" })).toBeVisible();
  await expect(anon.getByRole("link", { name: /Jellyfin/ })).toBeVisible();
  await expect(anon.locator("svg path").first()).toBeAttached();
  expect(external).toEqual([]);
  await ctx.close();

  // ⌘K finds the service.
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox").fill("jellyfin");
  await expect(page.getByRole("option", { name: /Jellyfin/ })).toBeVisible();
  await page.keyboard.press("Escape");
});

test("image updates: settings and a private registry", async ({ page }) => {
  await signIn(page);
  await page.goto("/updates");
  await expect(page.getByRole("heading", { name: "Updates", exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Check now" })).toBeVisible();

  await page.goto("/settings?tab=updates");
  await page.getByLabel("Check every").fill("12");
  await page.getByRole("button", { name: "Save" }).first().click();
  await expect(page.getByRole("status").getByText("Saved")).toBeVisible();

  await page.getByRole("button", { name: "Add registry" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Registry").fill("https://registry.lan:5000/");
  await dialog.getByLabel("Username").fill("ci");
  await dialog.getByLabel("Password or token").fill("s3cret-token");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("registry.lan:5000")).toBeVisible();

  // The password never comes back to the browser.
  const regs = await page.evaluate(async () => (await fetch("/api/registries")).text());
  expect(regs).not.toContain("s3cret-token");
  await page.reload();
  await expect(page.getByLabel("Check every")).toHaveValue("12");
});
