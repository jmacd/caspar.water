// Run from the browser suite with the pages built by check-site-inputs.py.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import puppeteer from "puppeteer";

const now = Date.now();
const ago = hours => new Date(now - hours * 3600000).toISOString();
const runs = {
  water: { state: "alarm", result: "exit-code", exit_code: "exited", exit_status: "3", completed_at: ago(7) },
  septic: { state: "healthy", result: "success", completed_at: ago(7) },
  site: { state: "healthy", result: "success", completed_at: ago(0) },
};
const labels = {
  water: ["Well", "Tank", "Pressure", "Chlorine", "Leak", "pH"],
  septic: ["Septic"],
  noyo: ["Station"],
  site: ["Site build"],
};
const files = new Map();
for (const file of ["monitoring.html", "status.html", "style.css", "theme.css", "monitor-status.css",
  "monitor-status.js", "assets/monitoring.css", "assets/scheduled-run.js"]) {
  files.set(`/${file}`, await readFile(join(process.env.CASPAR_PREVIEW, file)));
}

const browser = await puppeteer.launch({ headless: true, args: ["--no-sandbox", "--disable-setuid-sandbox"] });
try {
  for (const name of ["monitoring", "status"]) {
    const page = await browser.newPage();
    const requests = [];
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.evaluateOnNewDocument(() => {
      window.refreshes = [];
      window.setInterval = callback => window.refreshes.push(callback);
    });
    await page.setRequestInterception(true);
    page.on("request", request => {
      const { pathname } = new URL(request.url());
      const match = pathname.match(/^\/pond-status\/(\w+)\/(status|run)\.json$/);
      if (match) {
        const [, pond, kind] = match;
        requests.push(pathname);
        const data = kind === "run" ? runs[pond] : {
          schema_version: 4, pond, title: pond, state: "healthy",
          transaction_sequence: 1, generated_at: ago(0),
          checks: labels[pond].map((label, i) => ({
            label, description: "Current", state: "healthy", href: `/${pond}-${i}`,
          })),
        };
        return request.respond(data
          ? { contentType: "application/json", body: JSON.stringify(data) }
          : { status: 404 });
      }
      if (!files.has(pathname)) return request.respond({ status: 204 });
      const contentType = pathname.endsWith(".js") ? "text/javascript" :
        pathname.endsWith(".css") ? "text/css" : "text/html";
      return request.respond({ contentType, body: files.get(pathname) });
    });
    await page.goto(`http://localhost/${name}.html`, { waitUntil: "networkidle0" });
    const operator = name === "status";
    const ponds = operator ? Object.keys(labels) : ["water", "septic", "noyo"];
    const expected = ponds.flatMap(pond => (operator ? ["status", "run"] : ["status"])
      .map(kind => `/pond-status/${pond}/${kind}.json`));
    assert.deepEqual(requests.sort(), expected.sort(), name);
    const links = await page.$$eval("main a", nodes =>
      Object.fromEntries(nodes.map(a => [a.getAttribute("href"), a.textContent])));
    for (const pond of ponds) {
      labels[pond].forEach((label, i) =>
        assert.ok(links[`/${pond}-${i}`]?.includes(label), `${name}: missing ${label}`));
    }
    if (operator) {
      const outcomes = await page.$$eval("[data-run-url]", nodes =>
        Object.fromEntries(nodes.map(node => [node.dataset.runUrl, node.textContent])));
      assert.match(outcomes["/pond-status/water/run.json"], /alarm.*exit-code exited 3/);
      assert.match(outcomes["/pond-status/septic/run.json"], /stale/);
      assert.match(outcomes["/pond-status/noyo/run.json"], /unavailable.*HTTP 404/);
      assert.match(outcomes["/pond-status/site/run.json"], /healthy/);
      const water = '[data-run-url="/pond-status/water/run.json"]';
      delete runs.water;
      await page.evaluate(() => window.refreshes.forEach(callback => callback()));
      await page.waitForFunction(selector => document.querySelector(selector).textContent.includes("HTTP 404"), {}, water);
      assert.match(await page.$eval(water, node => node.textContent), /alarm.*exit-code exited 3/);
      runs.water = runs.site;
      await page.evaluate(() => window.refreshes.forEach(callback => callback()));
      await page.waitForSelector(`${water}[data-state="healthy"]`);
    }
    assert.deepEqual(errors, []);
    await page.close();
  }
} finally {
  await browser.close();
}
