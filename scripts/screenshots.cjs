// Retakes the README screenshots from a demo hub.
//   make && MINDON_DATA=$(mktemp -d) MINDON_ADDR=127.0.0.1:18400 ./bin/mindon --demo &
//   node scripts/screenshots.cjs            (run from the repo root)
// BASE overrides the hub URL. Images go to docs/screenshots at 2× scale.
const path = require("path");
const { chromium, devices } = require(require.resolve("playwright", { paths: [path.join(__dirname, "../web"), process.cwd()] }));

const BASE = process.env.BASE || "http://127.0.0.1:18400";
const OUT = path.join(__dirname, "../docs/screenshots/");

async function signIn(page) {
  await page.goto(BASE);
  await page.getByLabel("Email").fill("demo@mindon.local");
  await page.getByLabel("Password").fill("mindon-demo");
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.getByRole("heading", { name: "Overview" }).waitFor();
}

async function shot(page, url, name, wait = 2000) {
  if (url) await page.goto(BASE + url);
  await page.waitForTimeout(wait);
  await page.screenshot({ path: OUT + name });
  console.log("wrote", name);
}

(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
  await signIn(page);
  const get = async (p) => (await page.request.get(BASE + p)).json();
  const post = (p, body) =>
    page.evaluate(
      async ({ p, body }) => {
        const me = await (await fetch("/api/auth/me")).json();
        await fetch(p, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": me.csrf }, body: JSON.stringify(body) });
      },
      { p, body },
    );

  // Demo mode replays the api OOM kill shortly after start: wait for its incident.
  const listIncidents = async () => {
    const r = await get("/api/incidents");
    return r.items ?? r;
  };
  for (let i = 0; i < 60 && !(await listIncidents()).length; i++) await page.waitForTimeout(1000);
  const incidents = await listIncidents();
  if (!incidents.length) throw new Error("the demo incident never opened");

  await shot(page, "/", "overview.png", 3000);

  const systems = await get("/api/systems");
  await shot(page, `/servers/${systems[0].id}`, "server.png", 3000);
  await shot(page, "/containers", "containers.png");

  const containers = await get("/api/containers");
  const api = containers.find((c) => c.name === "api");
  const pg = containers.find((c) => c.name === "postgres");
  await shot(page, `/logs?c=${api.id}`, "logs.png", 3000);
  await shot(page, `/logs?c=${api.id},${pg.id}`, "logs-split.png", 3000);

  const monitors = await get("/api/monitors");
  await shot(page, "/monitors", "monitors.png");
  await shot(page, `/monitors/${monitors.find((m) => m.name === "API").id}`, "monitor.png", 2500);

  await shot(page, `/incidents/${incidents[0].id}`, "incident.png", 3000);

  await post("/api/api-keys", { name: "Prometheus", role: "viewer" });
  await post("/api/api-keys", { name: "Home Assistant", role: "editor", expiresInDays: 90 });
  await shot(page, "/settings?tab=api", "settings.png");

  await page.goto(BASE + "/servers");
  await page.getByRole("button", { name: "Add server" }).click();
  await page.getByRole("dialog").getByLabel("Name").fill("backup-box");
  await page.getByRole("button", { name: "Continue" }).click();
  await shot(page, "", "add-server.png", 1500);

  const pub = await browser.newPage({ viewport: { width: 1100, height: 1000 }, deviceScaleFactor: 2, colorScheme: "light" });
  await shot(pub, "/status/example", "status-page.png");

  const phone = await (await browser.newContext({ ...devices["iPhone 13"] })).newPage();
  await signIn(phone);
  await shot(phone, "/", "phone.png", 3000);

  await browser.close();
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
