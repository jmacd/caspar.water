// Run from the browser suite with the site built by check-site-inputs.py.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import puppeteer from "puppeteer";

const labels = {
  water: ["Well", "Tank", "Pressure", "Chlorine", "Leak", "pH"],
  septic: ["Septic"],
  noyo: ["Station"],
};
const files = new Map();
await assert.rejects(readFile(join(process.env.CASPAR_PREVIEW, "status.html")), { code: "ENOENT" });
for (const file of ["monitoring.html", "style.css", "theme.css", "monitor-status.css",
  "monitor-status.js", "assets/monitoring.css"]) {
  files.set(`/${file}`, await readFile(join(process.env.CASPAR_PREVIEW, file)));
}

const browser = await puppeteer.launch({ headless: true, args: ["--no-sandbox", "--disable-setuid-sandbox"] });
try {
  const page = await browser.newPage();
  const requests = [];
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.setRequestInterception(true);
  page.on("request", request => {
    const { pathname } = new URL(request.url());
    if (pathname.startsWith("/pond-status/")) {
      requests.push(pathname);
      const pond = pathname.match(/^\/pond-status\/(\w+)\/status\.json$/)?.[1];
      if (!Object.hasOwn(labels, pond)) return request.respond({ status: 404 });
      const data = {
        schema_version: 4, pond, title: pond, state: "healthy",
        transaction_sequence: 1, generated_at: new Date().toISOString(),
        checks: labels[pond].map((label, i) => ({
          label, description: "Current", state: "healthy", href: `/${pond}-${i}`,
        })),
      };
      return request.respond({ contentType: "application/json", body: JSON.stringify(data) });
    }
    if (!files.has(pathname)) return request.respond({ status: 204 });
    const contentType = pathname.endsWith(".js") ? "text/javascript" :
      pathname.endsWith(".css") ? "text/css" : "text/html";
    return request.respond({ contentType, body: files.get(pathname) });
  });
  await page.goto("http://localhost/monitoring.html", { waitUntil: "networkidle0" });
  const expected = Object.keys(labels).map(pond => `/pond-status/${pond}/status.json`);
  assert.deepEqual(requests.sort(), expected.sort());
  const links = await page.$$eval("main a", nodes =>
    Object.fromEntries(nodes.map(a => [a.getAttribute("href"), a.textContent])));
  for (const [pond, checks] of Object.entries(labels)) {
    checks.forEach((label, i) =>
      assert.ok(links[`/${pond}-${i}`]?.includes(label), `monitoring: missing ${label}`));
  }
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
