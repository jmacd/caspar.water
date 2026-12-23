---
title: Monitoring
weight: 60
layout: page
section: Main
---

## Monitoring

Caspar Water monitors well depth, tank level, system pressure, chlorine
feed, leak score and pH. Each chart shows the most recent readings from
left to right. Select a tile for more history.

<link rel="stylesheet" href="/assets/monitoring.css">

{{ monitor_status src="/pond-status/water/status.json" title="Water monitoring" /}}

---

<div class="monitor-other-systems">

{{ monitor_status src="/pond-status/septic/status.json" title="Septic monitoring" /}}

{{ monitor_status src="/pond-status/noyo/status.json" title="Noyo Harbor monitoring" /}}

</div>

[site stats](/analytics/caspar/)
