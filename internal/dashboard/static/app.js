/* ═══════════════════════════════════════════════════════════
   OCM Dashboard — Application Logic
   ═══════════════════════════════════════════════════════════ */

const $ = (sel) => document.querySelector(sel);
const $$ = (sel) => document.querySelectorAll(sel);

/* ─── Metric definitions ─── */
const METRICS = [
  { key: 'CSA', label: 'Configuration Surface Area', color: '#635bff', desc: 'Configurable parameters, env vars, resources, replicas' },
  { key: 'DD',  label: 'Dependency Depth',           color: '#0ea5e9', desc: 'Longest path in the service dependency graph' },
  { key: 'DB',  label: 'Dependency Breadth',          color: '#8b5cf6', desc: 'Direct upstream + downstream dependencies' },
  { key: 'CV',  label: 'Change Volatility',           color: '#f59e0b', desc: 'Commits affecting config in the last 30 days' },
  { key: 'FE',  label: 'Failure Exposure',             color: '#ef4444', desc: 'Exposed endpoints + external integrations' },
  { key: 'CDR', label: 'Configuration Drift Risk',     color: '#10b981', desc: 'Environment-specific overrides (dev/staging/prod)' },
];

const METRIC_COLOR = Object.fromEntries(METRICS.map(m => [m.key, m.color]));

/* ─── State ─── */
let state = {
  services: [],        // from /api/services
  overview: null,      // from /api/overview
  selectedService: null, // id — null means repo-wide view
  view: 'overview',
  explainInsights: {}, // serviceId -> latest explain insight response
  recommendInsights: {}, // serviceId -> latest recommend insight response
  settings: null,      // from /api/settings — the editable document
  settingsMeta: null,  // read-only context: key presence, features, defaults
  settingsDirty: false,
  models: [],          // from /api/settings/models
};

/* ─── API helper ─── */
async function apiRequest(path, init) {
  const headers = { Accept: 'application/json', ...(init?.headers || {}) };
  const res = await fetch(`/api${path}`, { ...init, headers });
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
  return res.json();
}

async function api(path) {
  return apiRequest(path);
}

async function recompute() {
  return apiRequest('/recompute', { method: 'POST' });
}

async function fetchExplainInsight(serviceId) {
  return api(`/services/${serviceId}/insights?kind=explain`);
}

async function generateExplainInsight(serviceId) {
  return apiRequest(`/services/${serviceId}/insights:generate?kind=explain`, { method: 'POST' });
}

async function fetchRecommendInsight(serviceId) {
  return api(`/services/${serviceId}/insights?kind=recommend`);
}

async function generateRecommendInsight(serviceId) {
  return apiRequest(`/services/${serviceId}/insights:generate?kind=recommend`, { method: 'POST' });
}

async function fetchSettings() {
  return api('/settings');
}

async function saveSettings(settings) {
  return apiRequest('/settings', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(settings),
  });
}

async function fetchModelCatalog() {
  return api('/settings/models');
}

/* ─── Format helpers ─── */
function fmt(n, decimals = 3) {
  if (n === null || n === undefined) return '--';
  if (Number.isInteger(n)) return String(n);
  return n.toFixed(decimals);
}

function fmtShort(n) {
  if (n === null || n === undefined) return '--';
  if (Number.isInteger(n)) return String(n);
  if (Math.abs(n) < 0.01) return '0';
  return n.toFixed(2);
}

function escapeHTML(s) {
  return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');
}

/* ─── Context helpers ─── */
function isRepoView() {
  return state.selectedService === null;
}

function getSelectedServiceData() {
  if (!state.overview || !state.overview.services) return null;
  return state.overview.services.find(s => s.id === state.selectedService) || null;
}

function getSelectedServiceName() {
  const svc = state.services.find(s => s.id === state.selectedService);
  return svc?.name ?? null;
}

/* ═══════════════════════════════════════════
   Data loading
   ═══════════════════════════════════════════ */
async function loadAll() {
  const dot = $('#statusDot');
  const txt = $('#statusText');

  try {
    await api('/healthz');
    dot.className = 'status-dot status-dot--ok';
    txt.textContent = 'API connected';
  } catch {
    dot.className = 'status-dot status-dot--err';
    txt.textContent = 'API unreachable';
    return;
  }

  try {
    const [services, overview] = await Promise.all([
      api('/services'),
      api('/overview'),
    ]);
    state.services = services || [];
    state.overview = overview;

    populateServiceList();
    populateServiceSelect();

    renderOverview();
    renderServicesTable();

    if (state.selectedService) {
      await loadServiceDetail(state.selectedService);
    }
  } catch (e) {
    console.error('Load failed:', e);
    $('#statusText').textContent = 'Load error: ' + e.message;
  }
}

async function recomputeAndReload() {
  const btn = $('#refreshBtn');
  const txt = $('#statusText');

  // Prevent overlapping clicks; backend also serializes runs.
  if (btn.disabled) return;

  const prevHTML = btn.innerHTML;
  btn.disabled = true;
  btn.textContent = 'Recomputing...';
  txt.textContent = 'Recomputing analysis...';

  try {
    await recompute();
    await loadAll();
  } catch (e) {
    // If recompute isn't enabled (older server), fall back to just reloading existing data.
    if (String(e.message || '').includes('501') || String(e.message || '').includes('404')) {
      await loadAll();
      return;
    }
    txt.textContent = 'Recompute error: ' + e.message;
  } finally {
    btn.disabled = false;
    // Restore icon + label.
    btn.innerHTML = prevHTML;
  }
}

/* ─── Populate sidebar service list ─── */
function populateServiceList() {
  const section = $('#serviceListSection');
  const container = $('#serviceList');
  container.innerHTML = '';

  if (state.services.length === 0) {
    section.style.display = 'none';
    return;
  }
  section.style.display = '';

  // "All Services" button at top
  const allBtn = document.createElement('button');
  allBtn.className = 'sidebar-svc sidebar-svc--all' + (isRepoView() ? ' active' : '');
  allBtn.textContent = 'All Services';
  allBtn.addEventListener('click', () => selectService(null));
  container.appendChild(allBtn);

  for (const s of state.services) {
    const btn = document.createElement('button');
    btn.className = 'sidebar-svc' + (state.selectedService === s.id ? ' active' : '');
    btn.textContent = s.name;
    btn.addEventListener('click', () => selectService(s.id));
    container.appendChild(btn);
  }
}

/* ─── Populate service select ─── */
function populateServiceSelect() {
  const sel = $('#serviceSelect');
  sel.innerHTML = '';

  // "All Services" option
  const allOpt = document.createElement('option');
  allOpt.value = '';
  allOpt.textContent = 'All Services (Repo)';
  if (isRepoView()) allOpt.selected = true;
  sel.appendChild(allOpt);

  for (const s of state.services) {
    const opt = document.createElement('option');
    opt.value = s.id;
    opt.textContent = s.name;
    if (state.selectedService === s.id) opt.selected = true;
    sel.appendChild(opt);
  }
  if (state.services.length > 0) {
    sel.style.display = '';
  }
}

function selectService(id) {
  state.selectedService = id;

  // Update sidebar highlights
  $$('.sidebar-svc').forEach(el => {
    el.classList.remove('active');
    if (id === null && el.classList.contains('sidebar-svc--all')) {
      el.classList.add('active');
    } else {
      const svc = state.services.find(s => s.name === el.textContent);
      if (svc && svc.id === id) el.classList.add('active');
    }
  });

  // Update select
  $('#serviceSelect').value = id === null ? '' : id;

  // Re-render overview with correct context
  renderOverview();

  // Load service detail charts (or clear them for repo view)
  if (id !== null) {
    loadServiceDetail(id);
  } else {
    renderAIExplainCard(null);
    renderAIRecommendCard(null);
    clearServiceCharts();
  }
}

function clearServiceCharts() {
  // Clear per-service charts when in repo-wide view
  const trendCanvas = $('#trendChart');
  const radarCanvas = $('#radarChart');
  const barCanvas = $('#barChart');

  for (const canvas of [trendCanvas, radarCanvas, barCanvas]) {
    if (!canvas) continue;
    const ctx = canvas.getContext('2d');
    const dpr = window.devicePixelRatio || 1;
    const rect = canvas.parentElement.getBoundingClientRect();
    const w = rect.width;
    const h = canvas === trendCanvas ? 200 : 280;
    canvas.width = w * dpr;
    canvas.height = h * dpr;
    canvas.style.width = w + 'px';
    canvas.style.height = h + 'px';
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, w, h);
    ctx.fillStyle = '#6b727d';
    ctx.font = '13px Inter, sans-serif';
    ctx.textAlign = 'center';
    ctx.fillText('Select a service to see detailed charts', w / 2, h / 2);
  }
}

/* ═══════════════════════════════════════════
   Render: Overview
   ═══════════════════════════════════════════ */
function renderOverview() {
  const ov = state.overview;
  if (!ov) return;

  if (isRepoView()) {
    renderRepoOverview(ov);
  } else {
    renderServiceOverview(ov);
  }
}

/* ─── Repo-wide overview ─── */
function renderRepoOverview(ov) {
  // Page title
  $('#pageTitle').textContent = 'Repository Overview';

  // Hero cards
  const ocmAvg = ov.ocmAvg;
  $('#heroOCM').textContent = ocmAvg != null ? fmt(ocmAvg) : '--';
  $('#heroOCMSub').textContent = `Average across ${ov.servicesWithOCM || 0} services`;
  $('#heroCountLabel').textContent = 'Services Analyzed';
  $('#heroCount').textContent = ov.serviceCount || 0;

  // Section header
  $('.section-header .section-title').textContent = 'Metric Breakdown';
  $('.section-header .section-sub').textContent = 'Aggregated across all services. Click a tile for details.';

  // Metric tiles — repo-wide aggregates
  const grid = $('#metricGrid');
  grid.innerHTML = '';

  for (const m of METRICS) {
    const agg = ov.metrics?.[m.key];
    const sum = agg?.sum ?? 0;
    const avg = agg?.avg;
    const count = agg?.count ?? 0;

    const tile = document.createElement('div');
    tile.className = 'metric-tile';
    tile.dataset.metric = m.key;
    tile.innerHTML = `
      <div class="metric-tile-indicator" style="background:${m.color}"></div>
      <div class="metric-tile-header">
        <span class="metric-tile-label">${m.key}</span>
        <span class="metric-tile-badge">${count} svc</span>
      </div>
      <div class="metric-tile-value">${fmtShort(avg)}</div>
      <div class="metric-tile-sub">${m.label}</div>
      <div class="metric-tile-detail">avg across repo &middot; total: ${fmtShort(sum)}</div>
      <div class="metric-tile-sparkline"><canvas height="32" data-metric="${m.key}"></canvas></div>
    `;
    // In repo view, clicking a tile is informational (no single service to show evidence for)
    // We'll show aggregate info or prompt to select a service
    tile.addEventListener('click', () => {
      // Switch to services view so user can pick a service
      switchView('services');
    });
    grid.appendChild(tile);
  }

  // Update chart section headers
  updateChartHeaders(null);

  // Deterministic insights
  renderBiggestMovers(ov);
  renderTrendAlerts(ov);

  const row = $('#serviceInsightsRow');
  if (row) row.style.display = 'none';

  const ruleCard = $('#ruleSummaryCard');
  if (ruleCard) ruleCard.style.display = 'none';
  renderAIExplainCard(null);
  renderAIRecommendCard(null);
}

function renderBiggestMovers(ov) {
  const card = $('#moversCard');
  const body = $('#moversTableBody');
  if (!card || !body) return;

  const movers = ov?.biggestMovers || [];
  if (!Array.isArray(movers) || movers.length === 0) {
    card.style.display = 'none';
    body.innerHTML = '';
    return;
  }

  card.style.display = '';
  body.innerHTML = '';

  for (const m of movers) {
    const tr = document.createElement('tr');
    tr.style.cursor = 'pointer';
    tr.addEventListener('click', () => {
      switchView('overview');
      selectService(m.serviceId);
    });

    const delta = Number(m.deltaOCM);
    const cls = !isFinite(delta) || Math.abs(delta) < 1e-12
      ? 'delta-zero'
      : (delta > 0 ? 'delta-pos' : 'delta-neg');

    tr.innerHTML = `
      <td class="svc-name">${escapeHTML(m.name)}</td>
      <td class="num">${fmt(m.prevOCM)}</td>
      <td class="num">${fmt(m.nextOCM)}</td>
      <td class="num"><span class="delta ${cls}">${delta >= 0 ? '+' : ''}${fmt(delta)}</span></td>
    `;
    body.appendChild(tr);
  }
}

function renderTrendAlerts(ov) {
  const card = $('#alertsCard');
  const body = $('#alertsTableBody');
  if (!card || !body) return;

  const alerts = ov?.trendAlerts || [];
  if (!Array.isArray(alerts) || alerts.length === 0) {
    card.style.display = 'none';
    body.innerHTML = '';
    return;
  }

  card.style.display = '';
  body.innerHTML = '';

  for (const a of alerts) {
    const tr = document.createElement('tr');
    tr.style.cursor = 'pointer';
    tr.addEventListener('click', () => {
      switchView('overview');
      selectService(a.serviceId);
    });

    const z = Number(a.z);
    const cls = !isFinite(z) || Math.abs(z) < 1e-12 ? 'delta-zero' : (z > 0 ? 'delta-pos' : 'delta-neg');

    tr.innerHTML = `
      <td class="svc-name">${escapeHTML(a.name)}</td>
      <td>${escapeHTML(a.metric || 'OCM')}</td>
      <td class="num">${fmt(Number(a.baseline))}</td>
      <td class="num">${fmt(Number(a.latest))}</td>
      <td class="num"><span class="delta ${cls}">${isFinite(z) ? z.toFixed(2) : '--'}</span></td>
    `;
    body.appendChild(tr);
  }
}

/* ─── Service-specific overview ─── */
function renderServiceOverview(ov) {
  const svcData = getSelectedServiceData();
  const svcName = getSelectedServiceName();

  // Repo-only insight card.
  const moversCard = $('#moversCard');
  if (moversCard) moversCard.style.display = 'none';
  const alertsCard = $('#alertsCard');
  if (alertsCard) alertsCard.style.display = 'none';

  // Summary card is service-only.
  const ruleCard = $('#ruleSummaryCard');
  if (ruleCard) ruleCard.style.display = '';

  renderServiceInsights(svcData);
  renderAIExplainCard(state.explainInsights[String(state.selectedService)] || null);
  renderAIRecommendCard(state.recommendInsights[String(state.selectedService)] || null);

  // Page title
  $('#pageTitle').textContent = svcName || 'Service Overview';

  // Hero cards — service-specific
  const ocm = svcData?.ocm;
  $('#heroOCM').textContent = ocm != null ? fmt(ocm) : '--';
  const pOCM = svcData?.percentiles?.OCM;
  $('#heroOCMSub').textContent = svcName
    ? `Composite score for ${svcName}${pOCM != null ? ` (p${pOCM})` : ''}`
    : 'Service composite score';
  // Show metric count for this service
  const metricCount = svcData?.metrics ? Object.keys(svcData.metrics).length : 0;
  $('#heroCountLabel').textContent = 'Metrics Active';
  $('#heroCount').textContent = metricCount;

  // Section header
  $('.section-header .section-title').textContent = 'Metric Breakdown';
  $('.section-header .section-sub').textContent = `Individual metric values for ${svcName || 'this service'}. Click a tile for evidence.`;

  // Metric tiles — service-specific values
  const grid = $('#metricGrid');
  grid.innerHTML = '';

  for (const m of METRICS) {
    const val = svcData?.metrics?.[m.key];
    const p = svcData?.percentiles?.[m.key];
    const badge = p != null ? `p${p}` : (svcName || 'svc');
    const detail = p != null ? `${m.desc} · p${p}` : m.desc;

    const tile = document.createElement('div');
    tile.className = 'metric-tile';
    tile.dataset.metric = m.key;
    tile.innerHTML = `
      <div class="metric-tile-indicator" style="background:${m.color}"></div>
      <div class="metric-tile-header">
        <span class="metric-tile-label">${m.key}</span>
        <span class="metric-tile-badge">${badge}</span>
      </div>
      <div class="metric-tile-value">${fmtShort(val)}</div>
      <div class="metric-tile-sub">${m.label}</div>
      <div class="metric-tile-detail">${detail}</div>
      <div class="metric-tile-sparkline"><canvas height="32" data-metric="${m.key}"></canvas></div>
    `;
    tile.addEventListener('click', () => openEvidence(m.key));
    grid.appendChild(tile);
  }

  // Update chart section headers
  updateChartHeaders(svcName);
}

function renderServiceInsights(svcData) {
  const row = $('#serviceInsightsRow');
  const outCard = $('#outliersCard');
  const simCard = $('#similarCard');
  const ruleCard = $('#ruleSummaryCard');
  const ruleBody = $('#ruleSummaryBody');
  if (!row || !outCard || !simCard) return;

  if (!svcData) {
    row.style.display = 'none';
    outCard.style.display = 'none';
    simCard.style.display = 'none';
    if (ruleCard) ruleCard.style.display = 'none';
    return;
  }

  // Rule-based summary (deterministic narrative)
  if (ruleCard && ruleBody) {
    const rs = state.overview?.ruleSummaries?.[String(svcData.id)] || state.overview?.ruleSummaries?.[svcData.id];
    if (!rs || (!rs.headline && !Array.isArray(rs.bullets))) {
      ruleCard.style.display = 'none';
      ruleBody.innerHTML = '';
    } else {
      ruleCard.style.display = '';
      const bullets = Array.isArray(rs.bullets) ? rs.bullets : [];
      ruleBody.innerHTML = `
        <div style="font-weight:600;color:var(--text-primary);margin-bottom:8px">${escapeHTML(rs.headline || '')}</div>
        <ul class="rule-list">${bullets.map(b => `<li>${escapeHTML(b)}</li>`).join('')}</ul>
      `;
    }
  }

  // Outliers
  const chips = $('#outliersChips');
  const empty = $('#outliersEmpty');
  const outs = Array.isArray(svcData.outliers) ? svcData.outliers : [];
  if (chips) chips.innerHTML = '';

  if (outs.length === 0) {
    outCard.style.display = '';
    if (empty) empty.style.display = '';
  } else {
    outCard.style.display = '';
    if (empty) empty.style.display = 'none';
    for (const o of outs) {
      const el = document.createElement('span');
      const dir = String(o.direction || '').toLowerCase();
      const cls = dir === 'low' ? 'chip chip--low' : 'chip chip--high';
      const z = Number(o.z);
      const zStr = isFinite(z) ? z.toFixed(2) : '--';
      const valStr = fmtShort(o.value);
      el.className = cls;
      el.textContent = `${o.metric} ${dir} (z=${zStr}, v=${valStr})`;
      chips?.appendChild(el);
    }
  }

  // Similar services
  const body = $('#similarTableBody');
  const sims = Array.isArray(svcData.similarServices) ? svcData.similarServices : [];
  if (body) body.innerHTML = '';

  if (sims.length === 0) {
    simCard.style.display = 'none';
  } else {
    simCard.style.display = '';
    for (const n of sims) {
      const tr = document.createElement('tr');
      tr.style.cursor = 'pointer';
      tr.addEventListener('click', () => {
        switchView('overview');
        selectService(n.serviceId);
      });
      const dist = Number(n.distance);
      const distStr = isFinite(dist) ? dist.toFixed(3) : '--';
      const diffs = Array.isArray(n.diffs) ? n.diffs : [];
      const diffTxt = diffs.length
        ? diffs.map(d => `${d.metric}:${(Number(d.delta) >= 0 ? '+' : '')}${Number(d.delta).toFixed(2)}`).join('  ')
        : '--';

      tr.innerHTML = `
        <td class="svc-name">${escapeHTML(n.name)}</td>
        <td class="num">${distStr}</td>
        <td style="max-width:360px;overflow:hidden;text-overflow:ellipsis">${escapeHTML(diffTxt)}</td>
      `;
      body?.appendChild(tr);
    }
  }

  // Row visibility
  row.style.display = (outCard.style.display !== 'none' || simCard.style.display !== 'none') ? '' : 'none';
}

function updateChartHeaders(svcName) {
  const trendCard = $('#trendCard');
  if (trendCard) {
    const sub = trendCard.querySelector('.card-sub');
    if (sub) {
      sub.textContent = svcName
        ? `Composite score over time for ${svcName}`
        : 'Select a service to see score trends';
    }
  }
}

/* ═══════════════════════════════════════════
   Render: Services Table
   ═══════════════════════════════════════════ */
function renderServicesTable() {
  const ov = state.overview;
  if (!ov || !ov.services) return;

  const tbody = $('#servicesTableBody');
  tbody.innerHTML = '';

  for (const s of ov.services) {
    const tr = document.createElement('tr');
    tr.style.cursor = 'pointer';
    if (state.selectedService === s.id) {
      tr.classList.add('selected');
    }
    tr.addEventListener('click', () => {
      switchView('overview');
      selectService(s.id);
    });

    const ocm = s.ocm != null ? s.ocm : null;
    const ocmDisplay = ocm != null ? fmt(ocm) : '--';
    const ocmPct = ocm != null ? Math.min(ocm * 100, 100) : 0;

    const pOCM = s.percentiles?.OCM;
    const svcLabel = pOCM != null ? `${escapeHTML(s.name)} <span class="metric-tile-badge" style="margin-left:8px">p${pOCM}</span>` : escapeHTML(s.name);

    tr.innerHTML = `
      <td class="svc-name">${svcLabel}</td>
      <td class="num">${fmtShort(s.metrics?.CSA)}</td>
      <td class="num">${fmtShort(s.metrics?.DD)}</td>
      <td class="num">${fmtShort(s.metrics?.DB)}</td>
      <td class="num">${fmtShort(s.metrics?.CV)}</td>
      <td class="num">${fmtShort(s.metrics?.FE)}</td>
      <td class="num">${fmtShort(s.metrics?.CDR)}</td>
      <td class="num ocm-cell">
        <div class="ocm-bar-wrap">
          <span>${ocmDisplay}</span>
          <div class="ocm-bar"><div class="ocm-bar-fill" style="width:${ocmPct}%"></div></div>
        </div>
      </td>
    `;
    tbody.appendChild(tr);
  }
}

/* ═══════════════════════════════════════════
   Load per-service detail (charts)
   ═══════════════════════════════════════════ */
async function loadServiceDetail(serviceId) {
  try {
    // Load all metric series + scores + AI insight state in parallel
    const [scores, explainState, recommendState, ...metricSeries] = await Promise.all([
      api(`/services/${serviceId}/scores`),
      fetchExplainInsight(serviceId),
      fetchRecommendInsight(serviceId),
      ...METRICS.map(m => api(`/services/${serviceId}/metrics/${m.key}`)),
    ]);

    state.explainInsights[String(serviceId)] = explainState;
    state.recommendInsights[String(serviceId)] = recommendState;
    const metricData = {};
    METRICS.forEach((m, i) => { metricData[m.key] = metricSeries[i]; });

    drawTrendChart(scores);
    drawRadarChart(serviceId, metricData);
    drawBarChart(serviceId, metricData);
    drawSparklines(metricData);
    if (state.selectedService === serviceId) {
      renderAIExplainCard(explainState);
      renderAIRecommendCard(recommendState);
    }
  } catch (e) {
    console.error('Service detail load failed:', e);
    const errState = {
      enabled: false,
      status: 'error',
      message: 'Failed to load AI insight state: ' + e.message,
    };
    renderAIExplainCard(errState);
    renderAIRecommendCard(errState);
  }
}

function renderAIExplainCard(data) {
  const card = $('#aiExplainCard');
  const btn = $('#aiExplainBtn');
  const status = $('#aiExplainStatus');
  const meta = $('#aiExplainMeta');
  const content = $('#aiExplainContent');
  const headline = $('#aiExplainHeadline');
  const summary = $('#aiExplainSummary');
  const drivers = $('#aiExplainDrivers');
  const evidence = $('#aiExplainEvidence');
  if (!card || !btn || !status || !meta || !content || !headline || !summary || !drivers || !evidence) return;

  if (isRepoView() || state.selectedService === null) {
    card.style.display = 'none';
    return;
  }
  card.style.display = '';
  btn.disabled = false;
  btn.textContent = 'Explain This Score';
  meta.style.display = 'none';
  content.style.display = 'none';
  drivers.innerHTML = '';
  evidence.innerHTML = '';
  headline.innerHTML = '';
  summary.textContent = '';

  if (!data) {
    status.textContent = 'Loading AI insight state...';
    return;
  }

  if (!data.enabled) {
    status.textContent = data.message || 'AI insight generation is disabled.';
    btn.disabled = true;
    return;
  }

  if (data.status !== 'ready' || !data.explanation) {
    status.textContent = data.message || 'No cached AI explanation yet.';
    return;
  }

  const ex = data.explanation;
  status.textContent = 'Cached explanation available.';
  const metaParts = [];
  if (ex.confidence) metaParts.push(`Confidence: ${ex.confidence}`);
  if (data.model) metaParts.push(`Model: ${data.model}`);
  if (data.createdAt) metaParts.push(`Generated: ${new Date(data.createdAt).toLocaleString()}`);
  if (metaParts.length > 0) {
    meta.style.display = '';
    meta.textContent = metaParts.join(' · ');
  }

  content.style.display = '';
  const conf = ex.confidence
    ? `<span class="exp-conf exp-conf--${escapeHTML(String(ex.confidence).toLowerCase())}">${escapeHTML(ex.confidence)}</span>`
    : '';
  headline.innerHTML = `<span>${escapeHTML(ex.headline || '')}</span>${conf}`;
  summary.textContent = ex.summary || '';

  const ds = Array.isArray(ex.drivers) ? ex.drivers : [];
  drivers.innerHTML = ds.map(d => {
    const normPct = Math.round(clamp01num(d.normalized) * 100);
    const sharePct = Math.round(clamp01num(d.contribution) * 100);
    const pctBadge = (d.percentile !== null && d.percentile !== undefined)
      ? `<span class="exp-pct" title="Cohort percentile">p${d.percentile}</span>` : '';
    const share = (d.contribution !== null && d.contribution !== undefined && d.contribution > 0)
      ? `<span class="exp-share" title="Share of composite score">${sharePct}% of score</span>` : '';
    return `<div class="exp-driver">
      <div class="exp-driver-head">
        <span class="exp-metric">${escapeHTML(d.metric || '')}</span>
        ${pctBadge}
        ${share}
        <span class="exp-norm">norm ${fmtShort(d.normalized)}</span>
      </div>
      <div class="exp-bar"><div class="exp-bar-fill" style="width:${normPct}%"></div></div>
      <div class="exp-why">${escapeHTML(d.why || '')}</div>
    </div>`;
  }).join('');

  const evs = Array.isArray(ex.evidence) ? ex.evidence : [];
  evidence.innerHTML = evs.map(item => `<li>${escapeHTML(item)}</li>`).join('');
}

function clamp01num(v) {
  v = Number(v) || 0;
  if (v < 0) return 0;
  if (v > 1) return 1;
  return v;
}

async function handleExplainGenerate() {
  const serviceId = state.selectedService;
  if (serviceId === null) return;

  const btn = $('#aiExplainBtn');
  const status = $('#aiExplainStatus');
  const prev = btn.textContent;
  btn.disabled = true;
  btn.textContent = 'Generating...';
  status.textContent = 'Generating AI explanation...';

  try {
    const resp = await generateExplainInsight(serviceId);
    state.explainInsights[String(serviceId)] = resp;
    renderAIExplainCard(resp);
  } catch (e) {
    status.textContent = 'AI explanation error: ' + e.message;
  } finally {
    btn.disabled = false;
    btn.textContent = prev;
  }
}

const PRIORITY_RANK = { high: 0, medium: 1, low: 2 };

function renderAIRecommendCard(data) {
  const card = $('#aiRecommendCard');
  const btn = $('#aiRecommendBtn');
  const status = $('#aiRecommendStatus');
  const meta = $('#aiRecommendMeta');
  const content = $('#aiRecommendContent');
  const headline = $('#aiRecommendHeadline');
  const list = $('#aiRecommendList');
  if (!card || !btn || !status || !meta || !content || !headline || !list) return;

  if (isRepoView() || state.selectedService === null) {
    card.style.display = 'none';
    return;
  }
  card.style.display = '';
  btn.disabled = false;
  btn.textContent = 'Recommend Fixes';
  meta.style.display = 'none';
  content.style.display = 'none';
  list.innerHTML = '';
  headline.textContent = '';

  if (!data) {
    status.textContent = 'Loading AI insight state...';
    return;
  }

  if (!data.enabled) {
    status.textContent = data.message || 'AI insight generation is disabled.';
    btn.disabled = true;
    return;
  }

  if (data.status !== 'ready' || !data.recommendations) {
    status.textContent = data.message || 'No cached AI recommendations yet.';
    return;
  }

  status.textContent = 'Cached recommendations available.';
  const metaParts = [];
  if (data.recommendations.confidence) metaParts.push(`Confidence: ${data.recommendations.confidence}`);
  if (data.model) metaParts.push(`Model: ${data.model}`);
  if (data.createdAt) metaParts.push(`Generated: ${new Date(data.createdAt).toLocaleString()}`);
  if (metaParts.length > 0) {
    meta.style.display = '';
    meta.textContent = metaParts.join(' · ');
  }

  content.style.display = '';
  headline.textContent = data.recommendations.headline || '';

  const recs = Array.isArray(data.recommendations.recommendations)
    ? data.recommendations.recommendations.slice()
    : [];
  recs.sort((a, b) => (PRIORITY_RANK[a.priority] ?? 3) - (PRIORITY_RANK[b.priority] ?? 3));

  list.innerHTML = recs.map(r => {
    const pr = (r.priority || 'low').toLowerCase();
    const effort = r.effort
      ? `<span class="rec-effort" title="Implementation effort">effort: ${escapeHTML(String(r.effort).toLowerCase())}</span>`
      : '';
    const steps = Array.isArray(r.steps) && r.steps.length > 0
      ? `<ol class="rec-steps">${r.steps.map(s => `<li>${escapeHTML(s)}</li>`).join('')}</ol>`
      : '';
    const impact = Array.isArray(r.expectedImpact) && r.expectedImpact.length > 0
      ? `<div class="rec-impact">Expected impact: ${r.expectedImpact.map(m => `<span class="rec-chip">${escapeHTML(m)} ↓</span>`).join(' ')}</div>`
      : '';
    const ev = Array.isArray(r.evidence) && r.evidence.length > 0
      ? `<div class="rec-addresses"><span class="rec-addresses-label">Addresses</span><ul class="rec-evidence">${r.evidence.map(e => `<li>${escapeHTML(e)}</li>`).join('')}</ul></div>`
      : '';
    return `<li class="rec-item">
      <div class="rec-head">
        <span class="rec-prio rec-prio--${escapeHTML(pr)}">${escapeHTML(pr)}</span>
        <span class="rec-metric">${escapeHTML(r.metric || '')}</span>
        ${effort}
        <span class="rec-title">${escapeHTML(r.title || '')}</span>
      </div>
      <div class="rec-rationale">${escapeHTML(r.rationale || '')}</div>
      ${steps}
      ${impact}
      ${ev}
    </li>`;
  }).join('');
}

async function handleRecommendGenerate() {
  const serviceId = state.selectedService;
  if (serviceId === null) return;

  const btn = $('#aiRecommendBtn');
  const status = $('#aiRecommendStatus');
  const prev = btn.textContent;
  btn.disabled = true;
  btn.textContent = 'Generating...';
  status.textContent = 'Generating AI recommendations...';

  try {
    const resp = await generateRecommendInsight(serviceId);
    state.recommendInsights[String(serviceId)] = resp;
    renderAIRecommendCard(resp);
  } catch (e) {
    status.textContent = 'AI recommendation error: ' + e.message;
  } finally {
    btn.disabled = false;
    btn.textContent = prev;
  }
}

/* ═══════════════════════════════════════════
   Charts — Trend line (OCM over time)
   ═══════════════════════════════════════════ */
function drawTrendChart(scores) {
  const canvas = $('#trendChart');
  const ctx = canvas.getContext('2d');
  const dpr = window.devicePixelRatio || 1;
  const rect = canvas.parentElement.getBoundingClientRect();
  const w = rect.width;
  const h = 200;
  canvas.width = w * dpr;
  canvas.height = h * dpr;
  canvas.style.width = w + 'px';
  canvas.style.height = h + 'px';
  ctx.scale(dpr, dpr);
  ctx.clearRect(0, 0, w, h);

  if (!scores || scores.length === 0) {
    ctx.fillStyle = '#6b727d';
    ctx.font = '13px Inter, sans-serif';
    ctx.textAlign = 'center';
    ctx.fillText('No score history yet. Run analysis multiple times to see trends.', w / 2, h / 2);
    return;
  }

  const pad = { top: 20, right: 20, bottom: 32, left: 48 };
  const cw = w - pad.left - pad.right;
  const ch = h - pad.top - pad.bottom;

  const vals = scores.map(s => s.score);
  const yMin = 0;
  const yMax = Math.max(1, ...vals) * 1.05;

  const xScale = (i) => pad.left + (i / Math.max(scores.length - 1, 1)) * cw;
  const yScale = (v) => pad.top + ch - ((v - yMin) / (yMax - yMin)) * ch;

  // Grid lines
  ctx.strokeStyle = 'rgba(255,255,255,0.06)';
  ctx.lineWidth = 1;
  for (let i = 0; i <= 4; i++) {
    const y = pad.top + (i / 4) * ch;
    ctx.beginPath();
    ctx.moveTo(pad.left, y);
    ctx.lineTo(w - pad.right, y);
    ctx.stroke();

    const label = (yMax - (i / 4) * (yMax - yMin)).toFixed(2);
    ctx.fillStyle = '#6b727d';
    ctx.font = '10px Inter, sans-serif';
    ctx.textAlign = 'right';
    ctx.fillText(label, pad.left - 8, y + 3);
  }

  // X-axis labels
  ctx.fillStyle = '#6b727d';
  ctx.font = '10px Inter, sans-serif';
  ctx.textAlign = 'center';
  const labelCount = Math.min(scores.length, 6);
  for (let i = 0; i < labelCount; i++) {
    const idx = Math.round((i / Math.max(labelCount - 1, 1)) * (scores.length - 1));
    const d = new Date(scores[idx].timestamp);
    const label = d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
    ctx.fillText(label, xScale(idx), h - 8);
  }

  // Area fill
  const grad = ctx.createLinearGradient(0, pad.top, 0, pad.top + ch);
  grad.addColorStop(0, 'rgba(99, 91, 255, 0.15)');
  grad.addColorStop(1, 'rgba(99, 91, 255, 0)');
  ctx.beginPath();
  ctx.moveTo(xScale(0), yScale(0));
  for (let i = 0; i < scores.length; i++) {
    ctx.lineTo(xScale(i), yScale(vals[i]));
  }
  ctx.lineTo(xScale(scores.length - 1), yScale(0));
  ctx.closePath();
  ctx.fillStyle = grad;
  ctx.fill();

  // Line
  ctx.beginPath();
  for (let i = 0; i < scores.length; i++) {
    const x = xScale(i);
    const y = yScale(vals[i]);
    if (i === 0) ctx.moveTo(x, y);
    else ctx.lineTo(x, y);
  }
  ctx.strokeStyle = '#635bff';
  ctx.lineWidth = 2;
  ctx.lineJoin = 'round';
  ctx.stroke();

  // Dots
  for (let i = 0; i < scores.length; i++) {
    ctx.beginPath();
    ctx.arc(xScale(i), yScale(vals[i]), 3, 0, Math.PI * 2);
    ctx.fillStyle = '#635bff';
    ctx.fill();
    ctx.strokeStyle = '#111318';
    ctx.lineWidth = 1.5;
    ctx.stroke();
  }
}

/* ═══════════════════════════════════════════
   Charts — Radar (normalized metrics)
   ═══════════════════════════════════════════ */
function drawRadarChart(serviceId, metricData) {
  const canvas = $('#radarChart');
  const ctx = canvas.getContext('2d');
  const dpr = window.devicePixelRatio || 1;
  const rect = canvas.parentElement.getBoundingClientRect();
  const w = rect.width;
  const h = 280;
  canvas.width = w * dpr;
  canvas.height = h * dpr;
  canvas.style.width = w + 'px';
  canvas.style.height = h + 'px';
  ctx.scale(dpr, dpr);
  ctx.clearRect(0, 0, w, h);

  const cx = w / 2;
  const cy = h / 2 + 4;
  const r = Math.min(cx, cy) - 40;

  const n = METRICS.length;
  const angleStep = (Math.PI * 2) / n;

  // Get latest value for each metric
  const svc = state.overview?.services?.find(s => s.id === serviceId);
  const rawVals = METRICS.map(m => {
    if (svc && svc.metrics && svc.metrics[m.key] != null) return svc.metrics[m.key];
    const series = metricData[m.key];
    return series && series.length > 0 ? series[series.length - 1].value : 0;
  });

  // Normalize to 0-1 range for the radar
  const maxVal = Math.max(...rawVals, 1);
  const normVals = rawVals.map(v => v / maxVal);

  // Draw concentric circles
  for (let ring = 1; ring <= 4; ring++) {
    const rr = (ring / 4) * r;
    ctx.beginPath();
    ctx.arc(cx, cy, rr, 0, Math.PI * 2);
    ctx.strokeStyle = 'rgba(255,255,255,0.06)';
    ctx.lineWidth = 1;
    ctx.stroke();
  }

  // Draw axes & labels
  for (let i = 0; i < n; i++) {
    const angle = -Math.PI / 2 + i * angleStep;
    const x = cx + r * Math.cos(angle);
    const y = cy + r * Math.sin(angle);
    ctx.beginPath();
    ctx.moveTo(cx, cy);
    ctx.lineTo(x, y);
    ctx.strokeStyle = 'rgba(255,255,255,0.06)';
    ctx.lineWidth = 1;
    ctx.stroke();

    // Label
    const lx = cx + (r + 20) * Math.cos(angle);
    const ly = cy + (r + 20) * Math.sin(angle);
    ctx.fillStyle = METRICS[i].color;
    ctx.font = '600 11px Inter, sans-serif';
    ctx.textAlign = Math.abs(Math.cos(angle)) < 0.1 ? 'center' : Math.cos(angle) > 0 ? 'left' : 'right';
    ctx.textBaseline = Math.abs(Math.sin(angle)) < 0.1 ? 'middle' : Math.sin(angle) > 0 ? 'top' : 'bottom';
    ctx.fillText(METRICS[i].key, lx, ly);
  }

  // Draw filled polygon
  ctx.beginPath();
  for (let i = 0; i < n; i++) {
    const angle = -Math.PI / 2 + i * angleStep;
    const v = normVals[i];
    const x = cx + r * v * Math.cos(angle);
    const y = cy + r * v * Math.sin(angle);
    if (i === 0) ctx.moveTo(x, y);
    else ctx.lineTo(x, y);
  }
  ctx.closePath();
  ctx.fillStyle = 'rgba(99, 91, 255, 0.12)';
  ctx.fill();
  ctx.strokeStyle = 'rgba(99, 91, 255, 0.6)';
  ctx.lineWidth = 1.5;
  ctx.stroke();

  // Dots at vertices
  for (let i = 0; i < n; i++) {
    const angle = -Math.PI / 2 + i * angleStep;
    const v = normVals[i];
    const x = cx + r * v * Math.cos(angle);
    const y = cy + r * v * Math.sin(angle);
    ctx.beginPath();
    ctx.arc(x, y, 4, 0, Math.PI * 2);
    ctx.fillStyle = METRICS[i].color;
    ctx.fill();
    ctx.strokeStyle = '#111318';
    ctx.lineWidth = 1.5;
    ctx.stroke();
  }
}

/* ═══════════════════════════════════════════
   Charts — Bar chart (raw values)
   ═══════════════════════════════════════════ */
function drawBarChart(serviceId, metricData) {
  const canvas = $('#barChart');
  const ctx = canvas.getContext('2d');
  const dpr = window.devicePixelRatio || 1;
  const rect = canvas.parentElement.getBoundingClientRect();
  const w = rect.width;
  const h = 280;
  canvas.width = w * dpr;
  canvas.height = h * dpr;
  canvas.style.width = w + 'px';
  canvas.style.height = h + 'px';
  ctx.scale(dpr, dpr);
  ctx.clearRect(0, 0, w, h);

  const svc = state.overview?.services?.find(s => s.id === serviceId);
  const vals = METRICS.map(m => {
    if (svc && svc.metrics && svc.metrics[m.key] != null) return svc.metrics[m.key];
    const series = metricData[m.key];
    return series && series.length > 0 ? series[series.length - 1].value : 0;
  });

  const pad = { top: 16, right: 16, bottom: 36, left: 48 };
  const cw = w - pad.left - pad.right;
  const ch = h - pad.top - pad.bottom;
  const n = METRICS.length;
  const barW = Math.min(cw / n * 0.6, 40);
  const gap = cw / n;
  const maxVal = Math.max(...vals, 1);

  // Grid
  ctx.strokeStyle = 'rgba(255,255,255,0.06)';
  ctx.lineWidth = 1;
  for (let i = 0; i <= 4; i++) {
    const y = pad.top + (i / 4) * ch;
    ctx.beginPath();
    ctx.moveTo(pad.left, y);
    ctx.lineTo(w - pad.right, y);
    ctx.stroke();

    const label = Math.round(maxVal - (i / 4) * maxVal);
    ctx.fillStyle = '#6b727d';
    ctx.font = '10px Inter, sans-serif';
    ctx.textAlign = 'right';
    ctx.fillText(label, pad.left - 8, y + 3);
  }

  // Bars
  for (let i = 0; i < n; i++) {
    const x = pad.left + gap * i + (gap - barW) / 2;
    const barH = (vals[i] / maxVal) * ch;
    const y = pad.top + ch - barH;

    // Bar with rounded top
    const radius = Math.min(barW / 2, 4);
    ctx.beginPath();
    ctx.moveTo(x, pad.top + ch);
    ctx.lineTo(x, y + radius);
    ctx.quadraticCurveTo(x, y, x + radius, y);
    ctx.lineTo(x + barW - radius, y);
    ctx.quadraticCurveTo(x + barW, y, x + barW, y + radius);
    ctx.lineTo(x + barW, pad.top + ch);
    ctx.closePath();
    ctx.fillStyle = METRICS[i].color + 'cc';
    ctx.fill();

    // Value label on top
    ctx.fillStyle = '#f0f0f3';
    ctx.font = '600 11px Inter, sans-serif';
    ctx.textAlign = 'center';
    if (vals[i] > 0) {
      ctx.fillText(fmtShort(vals[i]), x + barW / 2, y - 6);
    }

    // X-axis label
    ctx.fillStyle = METRICS[i].color;
    ctx.font = '600 11px Inter, sans-serif';
    ctx.fillText(METRICS[i].key, x + barW / 2, h - 10);
  }
}

/* ═══════════════════════════════════════════
   Charts — Sparklines (in metric tiles)
   ═══════════════════════════════════════════ */
function drawSparklines(metricData) {
  for (const m of METRICS) {
    const canvas = document.querySelector(`canvas[data-metric="${m.key}"]`);
    if (!canvas) continue;

    const ctx = canvas.getContext('2d');
    const dpr = window.devicePixelRatio || 1;
    const parent = canvas.parentElement;
    const w = parent.clientWidth;
    const h = 32;
    canvas.width = w * dpr;
    canvas.height = h * dpr;
    canvas.style.width = w + 'px';
    canvas.style.height = h + 'px';
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, w, h);

    const series = metricData[m.key];
    if (!series || series.length < 2) continue;

    const vals = series.map(p => p.value);
    const min = Math.min(...vals);
    const max = Math.max(...vals);
    const range = max - min || 1;

    // Area
    const grad = ctx.createLinearGradient(0, 0, 0, h);
    grad.addColorStop(0, m.color + '30');
    grad.addColorStop(1, m.color + '00');

    ctx.beginPath();
    ctx.moveTo(0, h);
    for (let i = 0; i < vals.length; i++) {
      const x = (i / (vals.length - 1)) * w;
      const y = h - 4 - ((vals[i] - min) / range) * (h - 8);
      ctx.lineTo(x, y);
    }
    ctx.lineTo(w, h);
    ctx.closePath();
    ctx.fillStyle = grad;
    ctx.fill();

    // Line
    ctx.beginPath();
    for (let i = 0; i < vals.length; i++) {
      const x = (i / (vals.length - 1)) * w;
      const y = h - 4 - ((vals[i] - min) / range) * (h - 8);
      if (i === 0) ctx.moveTo(x, y);
      else ctx.lineTo(x, y);
    }
    ctx.strokeStyle = m.color;
    ctx.lineWidth = 1.5;
    ctx.lineJoin = 'round';
    ctx.stroke();
  }
}

/* ═══════════════════════════════════════════
   Evidence modal
   ═══════════════════════════════════════════ */
async function openEvidence(metricType) {
  const serviceId = state.selectedService;
  if (!serviceId) return; // No evidence in repo-wide view

  const svc = state.services.find(s => s.id === serviceId);
  const serviceName = svc?.name ?? String(serviceId);
  const metricDef = METRICS.find(m => m.key === metricType);

  $('#modalTitle').textContent = `${metricType} — ${metricDef?.label || metricType}`;
  $('#modalSub').textContent = serviceName;
  $('#modalMeta').textContent = 'Loading...';

  const modal = $('#modal');
  modal.setAttribute('aria-hidden', 'false');

  const tbody = $('#evidenceTable tbody');
  tbody.innerHTML = '';

  try {
    const items = await api(`/services/${serviceId}/metrics/${metricType}/evidence`);
    $('#modalMeta').textContent = `${items.length} evidence item${items.length !== 1 ? 's' : ''} from the latest analysis run`;

    for (const it of items) {
      const tr = document.createElement('tr');
      const manifest = [it.manifestKind, it.manifestName].filter(Boolean).join(' / ');
      tr.innerHTML = `
        <td>${escapeHTML(it.component || '')}</td>
        <td><code>${escapeHTML(it.key || '')}</code></td>
        <td>${escapeHTML(it.value || '')}</td>
        <td>${escapeHTML(manifest || '--')}</td>
        <td style="max-width:220px;overflow:hidden;text-overflow:ellipsis">${escapeHTML(it.sourcePath || '--')}</td>
      `;
      tbody.appendChild(tr);
    }

    if (items.length === 0) {
      const tr = document.createElement('tr');
      tr.innerHTML = `<td colspan="5" style="color:var(--text-tertiary);text-align:center;padding:24px">No evidence recorded for this metric. The metric value may be zero, or evidence generation is not applicable.</td>`;
      tbody.appendChild(tr);
    }
  } catch (e) {
    $('#modalMeta').textContent = 'Error: ' + e.message;
  }
}

function closeModal() {
  $('#modal').setAttribute('aria-hidden', 'true');
}

/* ═══════════════════════════════════════════
   View switching
   ═══════════════════════════════════════════ */
/* ═══════════════════════════════════════════
   Settings
   ═══════════════════════════════════════════ */

// Bindings map each form control to its path in the settings document, so
// reading and writing the form stay in sync with one list.
const SETTINGS_BINDINGS = [
  { sel: '#setAIProvider',      path: ['ai', 'provider'],                   type: 'string' },
  { sel: '#setAIBaseURL',       path: ['ai', 'baseUrl'],                    type: 'string' },
  { sel: '#setAIDefaultModel',  path: ['ai', 'defaultModel'],               type: 'string' },
  { sel: '#setAITemperature',   path: ['ai', 'temperature'],                type: 'number' },
  { sel: '#setAITimeout',       path: ['ai', 'timeoutSeconds'],             type: 'int' },
  { sel: '#setServiceKey',      path: ['analysis', 'serviceKeyStrategy'],   type: 'string' },
  { sel: '#setCVWindow',        path: ['analysis', 'cvWindowDays'],         type: 'int' },
  { sel: '#setOutlierZ',        path: ['detection', 'outlierZ'],            type: 'number' },
  { sel: '#setTrendZ',          path: ['detection', 'trendZ'],              type: 'number' },
  { sel: '#setTrendBaselineK',  path: ['detection', 'trendBaselineK'],      type: 'int' },
  { sel: '#setTrendMinPoints',  path: ['detection', 'trendMinPoints'],      type: 'int' },
  { sel: '#setMoversLimit',     path: ['detection', 'moversLimit'],         type: 'int' },
  { sel: '#setAlertsLimit',     path: ['detection', 'alertsLimit'],         type: 'int' },
];

function getPath(obj, path) {
  return path.reduce((acc, k) => (acc == null ? acc : acc[k]), obj);
}

function setPath(obj, path, value) {
  const last = path[path.length - 1];
  const parent = path.slice(0, -1).reduce((acc, k) => (acc[k] = acc[k] || {}), obj);
  parent[last] = value;
}

function settingsBanner(kind, message) {
  const el = $('#settingsBanner');
  if (!message) {
    el.style.display = 'none';
    return;
  }
  el.className = `settings-status settings-status--${kind}`;
  el.textContent = message;
  el.style.display = '';
}

function markSettingsDirty(dirty) {
  state.settingsDirty = dirty;
  $('#settingsDirty').style.display = dirty ? '' : 'none';
}

async function loadSettings() {
  try {
    const payload = await fetchSettings();
    state.settings = payload.settings;
    state.settingsMeta = payload.meta;
    renderSettings();
    markSettingsDirty(false);
    // The catalog is best-effort: the model fields stay usable as free text.
    loadModelCatalog();
  } catch (err) {
    settingsBanner('err', `Could not load settings: ${err.message}`);
  }
}

async function loadModelCatalog() {
  try {
    const res = await fetchModelCatalog();
    state.models = res.models || [];
    if (res.warning) {
      $('#setModelHint').textContent =
        `Could not load the model list (${res.warning}). Type a model ID manually.`;
    } else if (state.models.length) {
      $('#setModelHint').textContent =
        `Used by any feature set to “Use default”. ${state.models.length} models available.`;
    }
    renderModelOptions();
  } catch (err) {
    $('#setModelHint').textContent =
      `Could not load the model list (${err.message}). Type a model ID manually.`;
  }
}

function renderModelOptions() {
  const list = $('#modelOptions');
  list.innerHTML = state.models
    .map(m => `<option value="${escapeHTML(m.id)}">${escapeHTML(m.name)}</option>`)
    .join('');
  // Feature dropdowns are rebuilt so they pick up the freshly loaded catalog,
  // but not while a control there has focus: the catalog can arrive mid-edit
  // and rebuilding would discard keystrokes not yet committed to state.
  if ($('#setFeatureModels')?.contains(document.activeElement)) {
    document.activeElement.addEventListener('blur', renderFeatureModels, { once: true });
    return;
  }
  renderFeatureModels();
}

function renderSettings() {
  const s = state.settings;
  if (!s) return;

  for (const b of SETTINGS_BINDINGS) {
    const el = $(b.sel);
    if (!el) continue;
    el.value = getPath(s, b.path);
  }
  $('#setAITemperatureValue').textContent = Number(s.ai.temperature).toFixed(2);

  const meta = state.settingsMeta || {};
  const dot = $('#setKeyDot');
  const text = $('#setKeyText');
  if (meta.apiKeyPresent) {
    dot.className = 'status-dot status-dot--ok';
    text.textContent = 'Key detected in environment';
  } else {
    dot.className = 'status-dot status-dot--err';
    text.textContent = 'No key found — AI requests will fail';
  }

  applyProviderState();
  renderFeatureModels();
}

// AI sub-fields are meaningless while the provider is off, so dim them.
function applyProviderState() {
  const off = $('#setAIProvider').value === 'off';
  $('#setAIFields').classList.toggle('is-disabled', off);
  $('#setFeatureModelsSection').classList.toggle('is-disabled', off);
}

function renderFeatureModels() {
  const container = $('#setFeatureModels');
  const s = state.settings;
  if (!container || !s) return;

  const features = (state.settingsMeta && state.settingsMeta.features) || [];
  container.innerHTML = '';

  for (const f of features) {
    const override = s.ai.featureModels && s.ai.featureModels[f.key];
    const row = document.createElement('div');
    row.className = 'feature-row';

    const known = state.models.some(m => m.id === override);
    const options = [
      `<option value="">Use default (${escapeHTML(s.ai.defaultModel)})</option>`,
      ...state.models.map(m =>
        `<option value="${escapeHTML(m.id)}"${m.id === override ? ' selected' : ''}>${escapeHTML(m.name)}</option>`),
    ];
    // Keep a model that isn't in the catalog (or a catalog that failed to load)
    // selectable rather than silently resetting it to the default.
    if (override && !known) {
      options.splice(1, 0, `<option value="${escapeHTML(override)}" selected>${escapeHTML(override)} (custom)</option>`);
    }

    row.innerHTML = `
      <div>
        <div class="feature-name">${escapeHTML(f.label)}</div>
        <div class="feature-meta">Currently: ${escapeHTML(f.model)}</div>
      </div>
      <div class="feature-controls">
        <select class="select" data-feature="${escapeHTML(f.key)}">${options.join('')}</select>
        <input class="input" type="text" list="modelOptions" data-feature-custom="${escapeHTML(f.key)}"
               placeholder="or type a model ID" value="${escapeHTML(override && !known ? override : '')}" />
      </div>`;

    row.querySelector('[data-feature]').addEventListener('change', (e) => {
      setFeatureModel(f.key, e.target.value);
    });
    row.querySelector('[data-feature-custom]').addEventListener('change', (e) => {
      setFeatureModel(f.key, e.target.value.trim());
    });
    container.appendChild(row);
  }
}

function setFeatureModel(feature, value) {
  const s = state.settings;
  if (!s) return;
  s.ai.featureModels = s.ai.featureModels || {};
  if (!value) delete s.ai.featureModels[feature];
  else s.ai.featureModels[feature] = value;
  markSettingsDirty(true);
}

// readSettingsForm returns the form contents, or null after reporting the first
// invalid field.
function readSettingsForm() {
  const out = JSON.parse(JSON.stringify(state.settings));
  for (const b of SETTINGS_BINDINGS) {
    const el = $(b.sel);
    if (!el) continue;
    let value = el.value;
    if (b.type === 'number' || b.type === 'int') {
      value = b.type === 'int' ? parseInt(value, 10) : parseFloat(value);
      if (Number.isNaN(value)) {
        settingsBanner('err', `${el.previousElementSibling?.textContent?.trim() || b.sel} needs a number.`);
        el.focus();
        return null;
      }
    } else {
      value = value.trim();
    }
    setPath(out, b.path, value);
  }
  return out;
}

async function handleSettingsSave() {
  const btn = $('#settingsSaveBtn');
  const payload = readSettingsForm();
  if (!payload) return;

  btn.disabled = true;
  btn.textContent = 'Saving...';
  try {
    const res = await saveSettings(payload);
    state.settings = res.settings;
    state.settingsMeta = res.meta;
    renderSettings();
    markSettingsDirty(false);
    settingsBanner('ok', 'Settings saved. Analysis changes apply on the next Refresh.');
    // Detection thresholds feed the overview, so pull fresh data.
    loadAll();
  } catch (err) {
    settingsBanner('err', extractError(err.message));
  } finally {
    btn.disabled = false;
    btn.textContent = 'Save settings';
  }
}

// Server errors arrive as "<status> <json body>"; show just the message.
function extractError(raw) {
  const match = raw.match(/\{[\s\S]*\}$/);
  if (match) {
    try {
      const parsed = JSON.parse(match[0]);
      if (parsed.error) return parsed.error;
    } catch { /* fall through to the raw text */ }
  }
  return raw;
}

function handleSettingsReset() {
  const defaults = state.settingsMeta && state.settingsMeta.defaults;
  if (!defaults) return;
  state.settings = JSON.parse(JSON.stringify(defaults));
  renderSettings();
  markSettingsDirty(true);
  settingsBanner('warn', 'Defaults restored in the form — click Save settings to apply them.');
}

function switchView(view) {
  state.view = view;
  $$('.sidebar-link').forEach(el => {
    el.classList.toggle('active', el.dataset.view === view);
  });
  $('#overviewView').style.display = view === 'overview' ? '' : 'none';
  $('#servicesView').style.display = view === 'services' ? '' : 'none';
  $('#settingsView').style.display = view === 'settings' ? '' : 'none';
  // The service picker doesn't apply to settings.
  $('#serviceSelect').style.display =
    view === 'settings' || state.services.length === 0 ? 'none' : '';

  if (view === 'services') {
    $('#pageTitle').textContent = 'Services';
  } else if (view === 'settings') {
    $('#pageTitle').textContent = 'Settings';
    settingsBanner(null, '');
    // Reloading on entry avoids showing a stale form if another tab saved.
    if (!state.settingsDirty) loadSettings();
  } else {
    // Re-render overview to set proper title
    renderOverview();
  }

  // Re-render charts when switching to overview (canvas sizing)
  if (view === 'overview' && state.selectedService) {
    setTimeout(() => loadServiceDetail(state.selectedService), 50);
  } else if (view === 'overview' && isRepoView()) {
    setTimeout(() => clearServiceCharts(), 50);
  }
}

/* ═══════════════════════════════════════════
   Event listeners
   ═══════════════════════════════════════════ */
document.addEventListener('DOMContentLoaded', () => {
  // Navigation
  $$('.sidebar-link').forEach(el => {
    el.addEventListener('click', () => switchView(el.dataset.view));
  });

  // Service select
  $('#serviceSelect').addEventListener('change', (e) => {
    const val = e.target.value;
    selectService(val === '' ? null : Number(val));
  });

  // Refresh (recompute + reload)
  $('#refreshBtn').addEventListener('click', recomputeAndReload);
  $('#aiExplainBtn')?.addEventListener('click', handleExplainGenerate);
  $('#aiRecommendBtn')?.addEventListener('click', handleRecommendGenerate);

  // Settings
  $('#settingsSaveBtn')?.addEventListener('click', handleSettingsSave);
  $('#settingsResetBtn')?.addEventListener('click', handleSettingsReset);
  for (const b of SETTINGS_BINDINGS) {
    $(b.sel)?.addEventListener('input', () => markSettingsDirty(true));
  }
  $('#setAIProvider')?.addEventListener('change', applyProviderState);
  $('#setAITemperature')?.addEventListener('input', (e) => {
    $('#setAITemperatureValue').textContent = Number(e.target.value).toFixed(2);
  });
  // Feature rows show the default model in their "Use default" label.
  $('#setAIDefaultModel')?.addEventListener('change', (e) => {
    if (state.settings) state.settings.ai.defaultModel = e.target.value.trim();
    renderFeatureModels();
  });
  window.addEventListener('beforeunload', (e) => {
    if (state.settingsDirty) e.preventDefault();
  });

  // Modal
  $('#closeModalBtn').addEventListener('click', closeModal);
  $('#modalBackdrop').addEventListener('click', closeModal);
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') closeModal();
  });

  // Mobile sidebar toggle
  $('#menuToggle').addEventListener('click', () => {
    $('#sidebar').classList.toggle('open');
  });

  // Resize handler for charts
  let resizeTimer;
  window.addEventListener('resize', () => {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => {
      if (state.selectedService) loadServiceDetail(state.selectedService);
      else clearServiceCharts();
    }, 200);
  });

  // Initial load
  loadAll();
});
