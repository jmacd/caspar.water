---
title: Pond Status
weight: 100
layout: page
hidden: true
---

## Pond Status

Sensor checks show when readings were observed and when the report was
evaluated. Each pond's scheduled run has a separate outcome. The "Site build"
check describes the pages currently being served.

<link rel="stylesheet" href="/assets/monitoring.css">

### Water

{{ monitor_status src="/pond-status/water/status.json" title="Water monitoring" /}}

<p class="scheduled-run" data-run-url="/pond-status/water/run.json">Loading scheduled run...</p>

### Septic

{{ monitor_status src="/pond-status/septic/status.json" title="Septic monitoring" /}}

<p class="scheduled-run" data-run-url="/pond-status/septic/run.json">Loading scheduled run...</p>

### Noyo Harbor

{{ monitor_status src="/pond-status/noyo/status.json" title="Noyo Harbor monitoring" /}}

<p class="scheduled-run" data-run-url="/pond-status/noyo/run.json">Loading scheduled run...</p>

### Site

{{ monitor_status src="/pond-status/site/status.json" title="Site monitoring" /}}

<p class="scheduled-run" data-run-url="/pond-status/site/run.json">Loading scheduled run...</p>

<script type="module" src="/assets/scheduled-run.js"></script>
