import { expect, type Page, test } from "@playwright/test";

// Phase 4's "done when": a container with a memory hog gets OOM-killed and
// Mindon opens one incident with the memory climb, the OOM event, a log
// line, the failed check and "Container … hit its memory limit".
//
// scripts/e2e.sh creates (but doesn't start) mindon-e2e-hog: a tiny HTTP
// server on :18291 whose main process grows by ~0.5 MB/s under a 64 MB limit.
test.skip(!process.env.E2E_DOCKER, "Docker is not available: no container to kill");

const HOG = "mindon-e2e-hog";

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByLabel("Username or email").fill("admin@example.com");
  await page.getByLabel("Password").fill("correct-horse");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}

/** Calls the API from the signed-in page, with its CSRF token. */
async function call<T = unknown>(page: Page, method: string, path: string, body?: unknown): Promise<T> {
  return page.evaluate(
    async ({ method, path, body }) => {
      const me = await (await fetch("/api/auth/me")).json();
      const res = await fetch(path, {
        method,
        headers: { "Content-Type": "application/json", "X-CSRF-Token": me.csrf },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      const text = await res.text();
      if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${text}`);
      return text ? JSON.parse(text) : null;
    },
    { method, path, body },
  ) as Promise<T>;
}

test("an OOM-killed container becomes one incident with its likely cause", async ({ page }) => {
  test.setTimeout(300_000);
  await signIn(page);

  // The hub sees the (created, not started) container.
  let hog: { id: number; systemId: string } | undefined;
  await expect
    .poll(
      async () => {
        const list = await call<{ id: number; name: string; systemId: string }[]>(page, "GET", "/api/containers");
        hog = list.find((c) => c.name === HOG);
        return !!hog;
      },
      { timeout: 40_000 },
    )
    .toBe(true);

  // Start it through Mindon (actions are off by default), and watch it.
  await call(page, "PUT", `/api/systems/${hog!.systemId}/settings`, { actionsEnabled: true });
  await call(page, "POST", `/api/containers/${hog!.id}/actions`, { action: "start" });
  const mon = await call<{ id: number }>(page, "POST", "/api/monitors", {
    name: "Hog API",
    type: "http",
    intervalSec: 20,
    retryIntervalSec: 5,
    retries: 1,
    timeoutSec: 3,
    systemId: hog!.systemId,
    containerName: HOG,
    config: { url: "http://127.0.0.1:18291/" },
  });
  await expect
    .poll(async () => (await call<{ monitor: { status: string } }>(page, "GET", `/api/monitors/${mon.id}`)).monitor.status, { timeout: 40_000 })
    .toBe("up");

  // The kernel kills it; the check fails; one incident opens.
  type Row = { id: number; title: string; likelyCause: string };
  let incidents: Row[] = [];
  await expect
    .poll(
      async () => {
        incidents = await call<Row[]>(page, "GET", "/api/incidents");
        return incidents.length;
      },
      { timeout: 180_000, intervals: [2000] },
    )
    .toBeGreaterThan(0);

  // Evidence arrives as the correlator re-runs (logs and metrics lag a bit).
  await expect
    .poll(async () => (await call<Row[]>(page, "GET", "/api/incidents"))[0]?.likelyCause, { timeout: 90_000, intervals: [3000] })
    .toBe(`Container ${HOG} hit its memory limit`);
  expect(await call<Row[]>(page, "GET", "/api/incidents")).toHaveLength(1);

  const id = incidents[0].id;
  type Detail = { events: { source: string; kind: string; text: string }[] };
  await expect
    .poll(
      async () => {
        await call(page, "POST", `/api/incidents/${id}/correlate`, {});
        const d = await call<Detail>(page, "GET", `/api/incidents/${id}`);
        const kinds = new Set(d.events.map((e) => e.kind));
        return ["c.container.memory", "c.container.oom", "c.log", "c.check.fail"].filter((k) => !kinds.has(k));
      },
      { timeout: 90_000, intervals: [5000] },
    )
    .toEqual([]);

  // And the timeline screen shows it, linked from the overview banner.
  await page.goto("/");
  await page.getByRole("alert").filter({ hasText: "Open timeline" }).first().click();
  await expect(page.getByText("Likely cause", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: `Container ${HOG} hit its memory limit` })).toBeVisible();
  await expect(page.getByText(`Container ${HOG} ran out of memory (OOMKilled)`).first()).toBeVisible();
  await expect(page.getByText(new RegExp(`Memory of ${HOG} climbed from`))).toBeVisible();
  await expect(page.getByText(/WARN heap usage/).first()).toBeVisible();
  await expect(page.getByText(/Hog API check failed/)).toBeVisible();
  await expect(page.getByText("Linked automatically")).toBeVisible();
});
