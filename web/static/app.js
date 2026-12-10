(() => {
  "use strict";

  const state = {
    links: [],
    latencyPoints: [],
    lastTriggerEl: null,
    sse: null,
  };

  const els = {
    html: document.documentElement,
    themeToggle: document.getElementById("themeToggle"),
    motionToggle: document.getElementById("motionToggle"),
    mobileMenuBtn: document.getElementById("mobileMenuBtn"),
    mobileNavDrawer: document.getElementById("mobileNavDrawer"),
    sseStatus: document.getElementById("sseStatus"),
    sseLabel: document.getElementById("sseLabel"),
    pixelStage: document.getElementById("pixelStage"),

    shortenForm: document.getElementById("shortenForm"),
    destInput: document.getElementById("destInput"),
    aliasInput: document.getElementById("aliasInput"),
    ttlSelect: document.getElementById("ttlSelect"),
    shortenBtn: document.getElementById("shortenBtn"),
    fillDemoBtn: document.getElementById("fillDemoBtn"),
    formFeedback: document.getElementById("formFeedback"),

    latestResult: document.getElementById("latestResult"),
    resultIdMeta: document.getElementById("resultIdMeta"),
    resultShortLink: document.getElementById("resultShortLink"),
    resultDest: document.getElementById("resultDest"),
    copyLatestBtn: document.getElementById("copyLatestBtn"),
    pingLatestBtn: document.getElementById("pingLatestBtn"),

    statNodeId: document.getElementById("statNodeId"),
    statWorkspaceTag: document.getElementById("statWorkspaceTag"),
    statGoVersion: document.getElementById("statGoVersion"),
    linksSubtext: document.getElementById("linksSubtext"),
    statLinks: document.getElementById("statLinks"),
    statRedirects: document.getElementById("statRedirects"),
    statHitRate: document.getElementById("statHitRate"),
    statP99: document.getElementById("statP99"),

    seedLinksBtn: document.getElementById("seedLinksBtn"),
    refreshLinksBtn: document.getElementById("refreshLinksBtn"),
    retryLinksBtn: document.getElementById("retryLinksBtn"),
    linksLoading: document.getElementById("linksLoading"),
    linksError: document.getElementById("linksError"),
    linksErrorText: document.getElementById("linksErrorText"),
    linksEmpty: document.getElementById("linksEmpty"),
    linksTableWrap: document.getElementById("linksTableWrap"),
    linksTbody: document.getElementById("linksTbody"),

    algoSelect: document.getElementById("algoSelect"),
    capInput: document.getElementById("capInput"),
    capValue: document.getElementById("capValue"),
    rpsInput: document.getElementById("rpsInput"),
    rpsValue: document.getElementById("rpsValue"),
    burstInput: document.getElementById("burstInput"),
    burstValue: document.getElementById("burstValue"),
    fireBurstBtn: document.getElementById("fireBurstBtn"),
    applyPolicyBtn: document.getElementById("applyPolicyBtn"),
    resetBucketBtn: document.getElementById("resetBucketBtn"),
    labFeedback: document.getElementById("labFeedback"),
    bucketStatusText: document.getElementById("bucketStatusText"),
    gateSvg: document.getElementById("gateSvg"),
    tokenTray: document.getElementById("tokenTray"),
    burstSummary: document.getElementById("burstSummary"),
    burstTileGrid: document.getElementById("burstTileGrid"),
    rateHeadersPre: document.getElementById("rateHeadersPre"),

    latencyCanvas: document.getElementById("latencyCanvas"),
    clearChartBtn: document.getElementById("clearChartBtn"),
    rtPercentiles: document.getElementById("rtPercentiles"),
    rtSingleflight: document.getElementById("rtSingleflight"),
    rtGoroutines: document.getElementById("rtGoroutines"),
    rtHeap: document.getElementById("rtHeap"),
    rtQueue: document.getElementById("rtQueue"),
    sseSubsMeta: document.getElementById("sseSubsMeta"),
    eventFeed: document.getElementById("eventFeed"),

    inspectDialog: document.getElementById("inspectDialog"),
    dialogTitle: document.getElementById("dialogTitle"),
    dialogBody: document.getElementById("dialogBody"),
    closeDialogBtn: document.getElementById("closeDialogBtn"),
  };

  function initPreferences() {
    const savedTheme = localStorage.getItem("bithop_theme");
    if (savedTheme === "dark" || savedTheme === "light") {
      applyTheme(savedTheme);
    }

    const prefersReduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const savedMotion = localStorage.getItem("bithop_motion");
    if (savedMotion === "on" || savedMotion === "off") {
      applyMotion(savedMotion);
    } else if (prefersReduced) {
      applyMotion("off");
    }
  }

  function applyTheme(theme) {
    els.html.setAttribute("data-theme", theme);
    localStorage.setItem("bithop_theme", theme);
    const isDark = theme === "dark";
    els.themeToggle.textContent = isDark ? "DAY MODE" : "CRT MODE";
    els.themeToggle.setAttribute("aria-pressed", String(isDark));
    drawLatencyChart();
  }

  function applyMotion(mode) {
    els.html.setAttribute("data-motion", mode);
    localStorage.setItem("bithop_motion", mode);
    const on = mode === "on";
    els.motionToggle.textContent = on ? "FX: ON" : "FX: OFF";
    els.motionToggle.setAttribute("aria-pressed", String(on));
  }

  function boostStageBriefly() {
    els.pixelStage.classList.add("boosted");
    window.setTimeout(() => els.pixelStage.classList.remove("boosted"), 1100);
  }

  function showBox(el, message, kind) {
    el.textContent = message;
    el.setAttribute("data-kind", kind || "info");
    el.hidden = false;
  }

  function formatLatency(us) {
    if (us === null || us === undefined) return "--";
    if (us >= 1000) return (us / 1000).toFixed(2) + " ms";
    return us + " us";
  }

  function formatExpiry(iso) {
    if (!iso) return "Never";
    const diff = Math.floor((new Date(iso).getTime() - Date.now()) / 1000);
    if (diff <= 0) return "Expired";
    if (diff < 60) return diff + "s left";
    if (diff < 3600) return Math.floor(diff / 60) + "m left";
    return Math.floor(diff / 3600) + "h left";
  }

  async function apiJSON(url, opts) {
    const res = await fetch(url, {
      headers: { "Content-Type": "application/json" },
      ...opts,
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(data.error || "Request failed with HTTP " + res.status);
    }
    return data;
  }

  async function loadLinks() {
    els.linksLoading.hidden = false;
    els.linksError.hidden = true;
    els.linksEmpty.hidden = true;
    els.linksTableWrap.hidden = true;

    try {
      const data = await apiJSON("/api/v1/links");
      state.links = data.links || [];
      if (data.workspace_tag && els.statWorkspaceTag) {
        els.statWorkspaceTag.textContent = data.workspace_tag;
      }
      if (els.linksSubtext && data.limit) {
        els.linksSubtext.textContent =
          "Private workspace (" + state.links.length + " / " + data.limit +
          " links in this browser session). Shared short URLs remain public.";
      }
      renderLinksTable();
    } catch (err) {
      els.linksLoading.hidden = true;
      els.linksErrorText.textContent = "Failed to load links: " + err.message;
      els.linksError.hidden = false;
    }
  }

  function renderLinksTable() {
    els.linksLoading.hidden = true;
    els.linksError.hidden = true;

    if (state.links.length === 0) {
      els.linksEmpty.hidden = false;
      els.linksTableWrap.hidden = true;
      return;
    }

    els.linksEmpty.hidden = true;
    els.linksTableWrap.hidden = false;
    els.linksTbody.innerHTML = "";

    for (const link of state.links) {
      const tr = document.createElement("tr");

      const codeTd = document.createElement("td");
      const a = document.createElement("a");
      a.className = "code-link";
      a.href = "/" + encodeURIComponent(link.code);
      a.target = "_blank";
      a.rel = "noopener noreferrer";
      a.textContent = "/" + link.code;
      codeTd.appendChild(a);

      const destTd = document.createElement("td");
      destTd.className = "dest-cell";
      destTd.title = link.destination;
      destTd.textContent = link.destination;

      const clicksTd = document.createElement("td");
      clicksTd.className = "mono-meta";
      clicksTd.textContent = String(link.clicks || 0);

      const cacheTd = document.createElement("td");
      const tag = document.createElement("span");
      tag.className = "cache-tag";
      tag.dataset.tier = link.cached_l1 ? "L1" : "COLD";
      tag.textContent = link.cached_l1 ? "L1 WARM" : "COLD";
      cacheTd.appendChild(tag);

      const expTd = document.createElement("td");
      expTd.className = "mono-meta";
      expTd.textContent = formatExpiry(link.expires_at);

      const actionsTd = document.createElement("td");
      const actWrap = document.createElement("div");
      actWrap.className = "row-actions";

      const copyBtn = makeBtn("Copy", "px-btn px-btn-xs", async () => {
        await copyText(link.short_url, copyBtn);
      });
      const pingBtn = makeBtn("Ping +1", "px-btn px-btn-xs", async () => {
        await pingLink(link.code, false);
      });
      const inspectBtn = makeBtn("Inspect", "px-btn px-btn-xs", () => {
        openInspectDialog(link.code, inspectBtn);
      });
      const delBtn = makeBtn("Delete", "px-btn px-btn-xs", async () => {
        await deleteLink(link.code);
      });

      actWrap.append(copyBtn, pingBtn, inspectBtn, delBtn);
      actionsTd.appendChild(actWrap);

      tr.append(codeTd, destTd, clicksTd, cacheTd, expTd, actionsTd);
      els.linksTbody.appendChild(tr);
    }
  }

  function makeBtn(label, className, onClick) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = className;
    b.textContent = label;
    b.addEventListener("click", onClick);
    return b;
  }

  async function copyText(text, btn) {
    const original = btn.textContent;
    try {
      await navigator.clipboard.writeText(text);
      btn.textContent = "Copied";
      window.setTimeout(() => { btn.textContent = original; }, 1200);
    } catch {
      btn.textContent = "Select URL";
      window.setTimeout(() => { btn.textContent = original; }, 1200);
    }
  }

  async function pingLink(code, evictCache) {
    try {
      const res = await apiJSON("/api/v1/links/" + encodeURIComponent(code) + "/ping", {
        method: "POST",
        body: JSON.stringify({ evict_cache: Boolean(evictCache) }),
      });
      boostStageBriefly();
      pushLatencyPoint(res.latency_us, res.cache_tier === "L1" ? "l1" : "origin");
      await loadLinks();
      return res;
    } catch (err) {
      showBox(els.formFeedback, "Ping failed: " + err.message, "error");
      return null;
    }
  }

  async function deleteLink(code) {
    try {
      await apiJSON("/api/v1/links/" + encodeURIComponent(code), { method: "DELETE" });
      await loadLinks();
    } catch (err) {
      showBox(els.formFeedback, "Delete failed: " + err.message, "error");
    }
  }

  async function openInspectDialog(code, triggerEl) {
    state.lastTriggerEl = triggerEl || null;
    els.dialogTitle.textContent = "Analytics: /" + code;
    els.dialogBody.innerHTML = "<p>Loading telemetry...</p>";
    els.inspectDialog.showModal();

    try {
      const data = await apiJSON("/api/v1/links/" + encodeURIComponent(code));
      renderInspectDialog(data.link);
    } catch (err) {
      els.dialogBody.innerHTML = "";
      const p = document.createElement("p");
      p.textContent = "Could not load link details: " + err.message;
      els.dialogBody.appendChild(p);
    }
  }

  function renderInspectDialog(link) {
    els.dialogBody.innerHTML = "";

    const meta = document.createElement("div");
    meta.className = "result-bay";
    meta.style.marginTop = "0";

    const urlRow = document.createElement("div");
    urlRow.className = "result-url-row";

    const a = document.createElement("a");
    a.className = "result-short-url";
    a.href = "/" + encodeURIComponent(link.code);
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    a.textContent = link.short_url;

    const btnWrap = document.createElement("div");
    btnWrap.className = "result-actions";

    const warmPing = makeBtn("Ping L1 Hit", "px-btn px-btn-xs", async () => {
      await pingLink(link.code, false);
      const updated = await apiJSON("/api/v1/links/" + encodeURIComponent(link.code));
      renderInspectDialog(updated.link);
    });
    const coldPing = makeBtn("Evict & Test Cold", "px-btn px-btn-xs", async () => {
      await pingLink(link.code, true);
      const updated = await apiJSON("/api/v1/links/" + encodeURIComponent(link.code));
      renderInspectDialog(updated.link);
    });
    btnWrap.append(warmPing, coldPing);
    urlRow.append(a, btnWrap);

    const dest = document.createElement("p");
    dest.className = "result-dest";
    dest.textContent = "Target: " + link.destination + " | Snowflake ID: " + link.id + " | Total Clicks: " + link.clicks;

    meta.append(urlRow, dest);
    els.dialogBody.appendChild(meta);

    const grid = document.createElement("div");
    grid.className = "breakdown-grid";
    grid.append(
      buildBreakdownBox("Referrers", link.referrers),
      buildBreakdownBox("Devices", link.devices)
    );
    els.dialogBody.appendChild(grid);

    const hitsBox = document.createElement("div");
    hitsBox.className = "breakdown-box";
    const h3 = document.createElement("h3");
    h3.textContent = "Recent Redirects";
    hitsBox.appendChild(h3);

    const list = document.createElement("ul");
    list.className = "kv-list";
    const hits = (link.recent_hits || []).slice().reverse().slice(0, 8);
    if (hits.length === 0) {
      const li = document.createElement("li");
      li.textContent = "No clicks recorded yet. Use Ping L1 Hit or Evict & Test Cold above.";
      list.appendChild(li);
    } else {
      for (const hit of hits) {
        const li = document.createElement("li");
        const left = document.createElement("span");
        left.textContent = hit.cache_tier + " | " + hit.referrer + " (" + hit.device + ")";
        const right = document.createElement("span");
        right.textContent = formatLatency(hit.latency_us);
        li.append(left, right);
        list.appendChild(li);
      }
    }
    hitsBox.appendChild(list);
    els.dialogBody.appendChild(hitsBox);
  }

  function buildBreakdownBox(title, obj) {
    const box = document.createElement("div");
    box.className = "breakdown-box";
    const h3 = document.createElement("h3");
    h3.textContent = title;
    box.appendChild(h3);

    const ul = document.createElement("ul");
    ul.className = "kv-list";
    const entries = Object.entries(obj || {}).sort((a, b) => b[1] - a[1]);
    if (entries.length === 0) {
      const li = document.createElement("li");
      li.textContent = "No clicks yet";
      ul.appendChild(li);
    } else {
      for (const [k, v] of entries) {
        const li = document.createElement("li");
        const kSpan = document.createElement("span");
        kSpan.textContent = k;
        const vSpan = document.createElement("span");
        vSpan.textContent = String(v);
        li.append(kSpan, vSpan);
        ul.appendChild(li);
      }
    }
    box.appendChild(ul);
    return box;
  }

  function renderTokenTray(remaining, limit) {
    const displayLimit = Math.min(limit || 20, 40);
    const filled = Math.max(0, Math.min(remaining || 0, displayLimit));
    els.bucketStatusText.textContent = "Bucket: " + remaining + " / " + limit + " tokens";
    els.gateSvg.setAttribute("data-state", remaining > 0 ? "open" : "blocked");

    els.tokenTray.innerHTML = "";
    for (let i = 0; i < displayLimit; i++) {
      const coin = document.createElement("span");
      coin.className = "token-coin" + (i < filled ? "" : " spent");
      coin.setAttribute("aria-hidden", "true");
      els.tokenTray.appendChild(coin);
    }
  }

  function applyStatsSnapshot(snap) {
    if (!snap) return;
    els.statNodeId.textContent = String(snap.node_id ?? 1);
    if (snap.workspace_tag && els.statWorkspaceTag) {
      els.statWorkspaceTag.textContent = snap.workspace_tag;
    }
    if (snap.runtime && snap.runtime.go_version) {
      els.statGoVersion.textContent = snap.runtime.go_version;
    }
    els.statLinks.textContent = String(snap.links_active ?? 0);
    els.statRedirects.textContent = String(snap.redirects_total ?? 0);

    if (snap.cache) {
      const total = (snap.cache.hits || 0) + (snap.cache.misses || 0);
      els.statHitRate.textContent = total > 0 ? Math.round((snap.cache.hit_ratio || 0) * 100) + "%" : "--";
    }
    if (snap.latency && snap.latency.samples > 0) {
      els.statP99.textContent = formatLatency(snap.latency.p99_us);
      els.rtPercentiles.textContent =
        formatLatency(snap.latency.p50_us) + " / " +
        formatLatency(snap.latency.p95_us) + " / " +
        formatLatency(snap.latency.p99_us);
    } else {
      els.statP99.textContent = "--";
      els.rtPercentiles.textContent = "-- / -- / --";
    }

    els.rtSingleflight.textContent = String(snap.singleflight_coalesced ?? 0);
    if (snap.runtime) {
      els.rtGoroutines.textContent = String(snap.runtime.goroutines ?? "--");
      els.rtHeap.textContent = (snap.runtime.heap_alloc_kb ?? 0) + " KB";
    }
    if (snap.analytics) {
      els.rtQueue.textContent = String(snap.analytics.queue_depth ?? 0);
      const subs = snap.analytics.sse_subscribers ?? 1;
      els.sseSubsMeta.textContent = subs + (subs === 1 ? " viewer" : " viewers");
    }

    if (snap.ratelimit && snap.ratelimit.bucket) {
      renderTokenTray(snap.ratelimit.bucket.remaining, snap.ratelimit.bucket.limit);
    }
    if (Array.isArray(snap.recent_events) && snap.recent_events.length > 0 && els.eventFeed.querySelector(".event-empty")) {
      els.eventFeed.innerHTML = "";
      for (const ev of snap.recent_events.slice(-15)) {
        prependEventRow(ev);
      }
    }
  }

  function prependEventRow(ev) {
    const empty = els.eventFeed.querySelector(".event-empty");
    if (empty) empty.remove();

    const li = document.createElement("li");
    li.className = "event-item";

    const left = document.createElement("span");
    const tag = document.createElement("span");
    tag.className = "event-tag";
    tag.dataset.type = ev.type || "info";
    tag.textContent = "[" + String(ev.type || "event").toUpperCase() + "]";
    left.append(tag, document.createTextNode(ev.summary || ""));

    const right = document.createElement("span");
    right.className = "mono-meta";
    if (ev.latency_us !== undefined && ev.latency_us > 0) {
      right.textContent = (ev.cache_tier ? ev.cache_tier + " " : "") + formatLatency(ev.latency_us);
    } else {
      const dt = ev.timestamp ? new Date(ev.timestamp) : new Date();
      right.textContent = dt.toTimeString().slice(0, 8);
    }

    li.append(left, right);
    els.eventFeed.prepend(li);
    while (els.eventFeed.children.length > 25) {
      els.eventFeed.lastElementChild.remove();
    }
  }

  function pushLatencyPoint(us, kind) {
    state.latencyPoints.push({ us: Math.max(1, Number(us) || 1), kind: kind || "l1" });
    if (state.latencyPoints.length > 42) {
      state.latencyPoints.shift();
    }
    drawLatencyChart();
  }

  function drawLatencyChart() {
    const canvas = els.latencyCanvas;
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    const style = getComputedStyle(document.documentElement);
    const bg = style.getPropertyValue("--surface-inset").trim();
    const ink = style.getPropertyValue("--ink").trim();
    const muted = style.getPropertyValue("--ink-muted").trim();
    const teal = style.getPropertyValue("--teal-bright").trim();
    const amber = style.getPropertyValue("--amber-fill").trim();
    const accent = style.getPropertyValue("--accent").trim();

    const w = canvas.width;
    const h = canvas.height;
    ctx.clearRect(0, 0, w, h);
    ctx.fillStyle = bg;
    ctx.fillRect(0, 0, w, h);

    // Subtle horizontal reference lines
    ctx.strokeStyle = muted;
    ctx.globalAlpha = 0.25;
    ctx.lineWidth = 1;
    for (let y = 36; y < h - 24; y += 44) {
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(w, y);
      ctx.stroke();
    }
    ctx.globalAlpha = 1;

    const pts = state.latencyPoints;
    if (pts.length === 0) {
      ctx.fillStyle = muted;
      ctx.font = '600 13px "IBM Plex Mono", monospace';
      ctx.textAlign = "center";
      ctx.fillText("No latency samples yet. Ping a link or fire a burst.", w / 2, h / 2);
      return;
    }

    const maxUS = Math.max(50, ...pts.map((p) => p.us));
    const padX = 16;
    const padTop = 24;
    const padBot = 26;
    const usableW = w - padX * 2;
    const usableH = h - padTop - padBot;
    const gap = 4;
    const barW = Math.max(6, Math.floor((usableW - gap * (42 - 1)) / 42));

    pts.forEach((pt, idx) => {
      const ratio = Math.min(1, pt.us / maxUS);
      const barH = Math.max(6, Math.round(ratio * usableH));
      const x = padX + idx * (barW + gap);
      const y = h - padBot - barH;

      ctx.fillStyle = pt.kind === "blocked" ? accent : pt.kind === "origin" ? amber : teal;
      ctx.fillRect(x, y, barW, barH);
      ctx.strokeStyle = ink;
      ctx.lineWidth = 1.5;
      ctx.strokeRect(x, y, barW, barH);
    });

    ctx.fillStyle = ink;
    ctx.font = '600 11px "IBM Plex Mono", monospace';
    ctx.textAlign = "left";
    ctx.fillText("scale max: " + formatLatency(maxUS), 12, 16);
    ctx.textAlign = "right";
    ctx.fillText(pts.length + " samples", w - 12, 16);
  }

  function connectSSE() {
    if (state.sse) state.sse.close();
    const es = new EventSource("/api/v1/stream");
    state.sse = es;

    es.onopen = () => {
      els.sseStatus.setAttribute("data-connected", "true");
      els.sseLabel.textContent = "SSE: LIVE";
    };

    es.onerror = () => {
      els.sseStatus.setAttribute("data-connected", "false");
      els.sseLabel.textContent = "SSE: RECONNECTING";
    };

    es.addEventListener("snapshot", (ev) => {
      try {
        applyStatsSnapshot(JSON.parse(ev.data));
      } catch {}
    });

    es.addEventListener("activity", (ev) => {
      try {
        const data = JSON.parse(ev.data);
        prependEventRow(data);
        boostStageBriefly();
        if (data.type === "redirect") {
          pushLatencyPoint(data.latency_us, data.cache_tier === "L1" ? "l1" : "origin");
          loadLinks();
        }
      } catch {}
    });
  }

  async function initRateLimitLab() {
    try {
      const data = await apiJSON("/api/v1/ratelimit");
      if (data.policy) {
        els.algoSelect.value = data.policy.algorithm || "token_bucket";
        els.capInput.value = String(data.policy.capacity || 20);
        els.capValue.textContent = els.capInput.value;
        els.rpsInput.value = String(Math.round(data.policy.refill_rps || 5));
        els.rpsValue.textContent = els.rpsInput.value;
      }
      if (data.bucket) {
        renderTokenTray(data.bucket.remaining, data.bucket.limit);
      }
    } catch {}
  }

  // Event wiring
  els.themeToggle.addEventListener("click", () => {
    const next = els.html.getAttribute("data-theme") === "dark" ? "light" : "dark";
    applyTheme(next);
  });

  els.motionToggle.addEventListener("click", () => {
    const next = els.html.getAttribute("data-motion") === "on" ? "off" : "on";
    applyMotion(next);
  });

  els.mobileMenuBtn.addEventListener("click", () => {
    const open = !els.mobileNavDrawer.hidden;
    els.mobileNavDrawer.hidden = open;
    els.mobileMenuBtn.setAttribute("aria-expanded", String(!open));
  });

  els.mobileNavDrawer.querySelectorAll("a").forEach((link) => {
    link.addEventListener("click", () => {
      els.mobileNavDrawer.hidden = true;
      els.mobileMenuBtn.setAttribute("aria-expanded", "false");
    });
  });

  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !els.mobileNavDrawer.hidden) {
      els.mobileNavDrawer.hidden = true;
      els.mobileMenuBtn.setAttribute("aria-expanded", "false");
      els.mobileMenuBtn.focus();
    }
  });

  els.fillDemoBtn.addEventListener("click", () => {
    els.destInput.value = "https://go.dev/blog/context";
    els.aliasInput.value = "";
    els.destInput.focus();
  });

  els.shortenForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    els.formFeedback.hidden = true;

    const destination = els.destInput.value.trim();
    const alias = els.aliasInput.value.trim();
    const ttlSeconds = Number(els.ttlSelect.value) || 0;

    if (!destination) {
      showBox(els.formFeedback, "Enter a destination URL starting with http:// or https://.", "error");
      els.destInput.focus();
      return;
    }

    els.shortenBtn.disabled = true;
    els.shortenBtn.textContent = "Creating...";

    try {
      const data = await apiJSON("/api/v1/links", {
        method: "POST",
        body: JSON.stringify({ destination, alias, ttl_seconds: ttlSeconds }),
      });
      const link = data.link;
      els.resultIdMeta.textContent = "Snowflake ID " + link.id;
      els.resultShortLink.href = "/" + encodeURIComponent(link.code);
      els.resultShortLink.textContent = link.short_url;
      els.resultDest.textContent = "Redirects to: " + link.destination;
      els.latestResult.hidden = false;

      els.copyLatestBtn.onclick = () => copyText(link.short_url, els.copyLatestBtn);
      els.pingLatestBtn.onclick = () => pingLink(link.code, false);

      els.destInput.value = "";
      els.aliasInput.value = "";
      boostStageBriefly();
      await loadLinks();
    } catch (err) {
      showBox(els.formFeedback, err.message, "error");
    } finally {
      els.shortenBtn.disabled = false;
      els.shortenBtn.textContent = "Shorten URL";
    }
  });

  els.seedLinksBtn.addEventListener("click", async () => {
    els.seedLinksBtn.disabled = true;
    try {
      await apiJSON("/api/v1/links/seed", { method: "POST" });
      await loadLinks();
    } catch (err) {
      showBox(els.formFeedback, err.message, "error");
    } finally {
      els.seedLinksBtn.disabled = false;
    }
  });

  els.refreshLinksBtn.addEventListener("click", loadLinks);
  els.retryLinksBtn.addEventListener("click", loadLinks);

  els.capInput.addEventListener("input", () => { els.capValue.textContent = els.capInput.value; });
  els.rpsInput.addEventListener("input", () => { els.rpsValue.textContent = els.rpsInput.value; });
  els.burstInput.addEventListener("input", () => { els.burstValue.textContent = els.burstInput.value; });

  els.applyPolicyBtn.addEventListener("click", async () => {
    els.labFeedback.hidden = true;
    try {
      const data = await apiJSON("/api/v1/ratelimit", {
        method: "PUT",
        body: JSON.stringify({
          algorithm: els.algoSelect.value,
          capacity: Number(els.capInput.value),
          refill_rps: Number(els.rpsInput.value),
        }),
      });
      renderTokenTray(data.bucket.remaining, data.bucket.limit);
      showBox(els.labFeedback, "Policy updated and bucket reset.", "ok");
    } catch (err) {
      showBox(els.labFeedback, err.message, "error");
    }
  });

  els.resetBucketBtn.addEventListener("click", async () => {
    els.labFeedback.hidden = true;
    try {
      const data = await apiJSON("/api/v1/ratelimit/reset", { method: "POST" });
      renderTokenTray(data.bucket.remaining, data.bucket.limit);
      showBox(els.labFeedback, "Bucket refilled to full capacity.", "ok");
    } catch (err) {
      showBox(els.labFeedback, err.message, "error");
    }
  });

  els.fireBurstBtn.addEventListener("click", async () => {
    els.labFeedback.hidden = true;
    els.fireBurstBtn.disabled = true;
    els.fireBurstBtn.textContent = "Firing...";
    try {
      const data = await apiJSON("/api/v1/lab/burst", {
        method: "POST",
        body: JSON.stringify({ requests: Number(els.burstInput.value) }),
      });

      els.burstSummary.textContent = data.allowed + " allowed (200) | " + data.blocked + " blocked (429)";
      els.burstTileGrid.innerHTML = "";
      for (const tile of data.tiles || []) {
        const el = document.createElement("span");
        const isOK = tile.status === 200;
        el.className = "burst-tile " + (isOK ? "ok" : "blocked");
        el.textContent = "#" + tile.seq + " " + tile.status;
        el.title = "Latency: " + tile.latency_us + " us, Remaining: " + tile.remaining;
        els.burstTileGrid.appendChild(el);
        pushLatencyPoint(Math.max(5, tile.latency_us), isOK ? "l1" : "blocked");
      }

      if (data.headers) {
        els.rateHeadersPre.textContent =
          "X-RateLimit-Limit: " + data.headers["X-RateLimit-Limit"] + "\n" +
          "X-RateLimit-Remaining: " + data.headers["X-RateLimit-Remaining"] + "\n" +
          "X-RateLimit-Reset: " + data.headers["X-RateLimit-Reset"] + "\n" +
          "Retry-After: " + data.headers["Retry-After"];
      }
      renderTokenTray(Number(data.headers["X-RateLimit-Remaining"] || 0), data.policy.capacity);
      boostStageBriefly();
    } catch (err) {
      showBox(els.labFeedback, err.message, "error");
    } finally {
      els.fireBurstBtn.disabled = false;
      els.fireBurstBtn.textContent = "Fire Concurrent Burst";
    }
  });

  els.clearChartBtn.addEventListener("click", () => {
    state.latencyPoints = [];
    drawLatencyChart();
  });

  document.querySelectorAll(".copy-cmd").forEach((btn) => {
    btn.addEventListener("click", () => {
      copyText(btn.getAttribute("data-cmd") || "", btn);
    });
  });

  els.closeDialogBtn.addEventListener("click", () => els.inspectDialog.close());
  els.inspectDialog.addEventListener("click", (e) => {
    if (e.target === els.inspectDialog) els.inspectDialog.close();
  });
  els.inspectDialog.addEventListener("close", () => {
    if (state.lastTriggerEl) state.lastTriggerEl.focus();
  });

  // Boot
  initPreferences();
  drawLatencyChart();
  loadLinks();
  initRateLimitLab();
  connectSSE();
})();
