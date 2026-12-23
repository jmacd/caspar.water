const staleAfter = 6 * 60 * 60 * 1000;
const clock = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

async function fetchRun(url) {
  const response = await fetch(url, {
    cache: "no-store", mode: "same-origin", signal: AbortSignal.timeout(15000),
  });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  const run = await response.json();
  const completed = Date.parse(run.completed_at);
  if (!Number.isFinite(completed) || !["healthy", "alarm"].includes(run.state)
      || typeof run.result !== "string") {
    throw new Error("Invalid scheduled-run outcome");
  }
  return { ...run, completed };
}

function renderRun(element, run, warning) {
  if (!run) {
    element.dataset.state = "unavailable";
    element.textContent = `Scheduled run unavailable: ${warning}`;
    return;
  }
  const stale = run.state === "healthy" && Date.now() - run.completed > staleAfter;
  const state = stale ? "stale" : run.state;
  const outcome = run.state === "healthy" ? "Succeeded" :
    `Failed: ${[run.result, run.exit_code, run.exit_status].filter(Boolean).join(" ")}`;
  element.dataset.state = warning && state !== "alarm" ? "unavailable" : state;
  element.textContent = `Scheduled run (${state}): ${outcome} at ${clock.format(run.completed)}.` +
    (warning ? ` Last known outcome; refresh failed: ${warning}` : "");
}

for (const element of document.querySelectorAll("[data-run-url]")) {
  let last;
  async function refresh() {
    try {
      last = await fetchRun(element.dataset.runUrl);
    } catch (error) {
      renderRun(element, last, error.message);
      return;
    }
    renderRun(element, last);
  }
  refresh();
  setInterval(() => {
    if (!document.hidden) refresh();
  }, 60_000);
}
