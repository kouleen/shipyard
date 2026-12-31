// 构建记录：分页列表、状态筛选、运行详情（步骤时间线 + SSE 实时日志）。
import { api } from '../api.js';
import {
  openModal, confirmDialog, toast, escapeHTML, formatTime, formatDuration,
  downloadText, debounce, runStatusBadge, shortSHA,
} from '../ui.js';

const PAGE_SIZE = 10;
const MAX_LOG_LINES = 3000;

let page = 1;
let statusFilter = '';
let projectFilter = 0;

export const runsView = {
  async render(el) {
    // 从应用卡片点「记录」进入时带上项目筛选。
    const preset = Number(sessionStorage.getItem('shipyard.runProject') || 0);
    if (preset) {
      projectFilter = preset;
      sessionStorage.removeItem('shipyard.runProject');
    }

    el.innerHTML = `
      <div class="panel">
        <div class="panel-head">
          <div class="title">构建记录</div>
          <div class="spacer"></div>
          <select id="runProjectFilter" class="input-sm" style="width:190px"></select>
          <select id="runStatusFilter" class="input-sm" style="width:122px">
            <option value="">全部状态</option>
            <option value="queued">排队中</option>
            <option value="running">进行中</option>
            <option value="success">成功</option>
            <option value="failed">失败</option>
          </select>
          <span class="muted list-count" id="runCount"></span>
        </div>
        <div class="panel-body table-wrap">
          <div id="runTable"><div class="loading">加载中…</div></div>
          <div id="runPager" class="pager"></div>
        </div>
      </div>`;

    const table = el.querySelector('#runTable');
    const pager = el.querySelector('#runPager');
    const projectSel = el.querySelector('#runProjectFilter');
    const statusSel = el.querySelector('#runStatusFilter');
    const countEl = el.querySelector('#runCount');
    const visible = () => el.isConnected;

    let projects = [];
    try {
      projects = await api.get('/projects');
    } catch {
      projects = [];
    }
    if (projectFilter && !projects.some((p) => p.id === projectFilter)) {
      projectFilter = 0;
    }
    projectSel.innerHTML = '<option value="0">全部应用</option>' + projects
      .map((p) => `<option value="${p.id}" ${p.id === projectFilter ? 'selected' : ''}>${escapeHTML(p.name)}</option>`)
      .join('');
    statusSel.value = statusFilter;

    async function load() {
      if (!visible()) return;
      const params = new URLSearchParams({ page: String(page), page_size: String(PAGE_SIZE) });
      if (statusFilter) params.set('status', statusFilter);
      if (projectFilter) params.set('project_id', String(projectFilter));
      table.innerHTML = '<div class="loading">加载中…</div>';
      pager.innerHTML = '';
      try {
        const data = await api.get('/runs?' + params.toString());
        if (!data.items.length) {
          if (page > 1) {
            page -= 1;
            await load();
            return;
          }
          table.innerHTML = '<div class="empty"><div class="icon">🧾</div>暂无构建记录，去「应用管理」触发一次构建吧</div>';
          countEl.textContent = '共 0 条';
          renderPager(data.total);
          return;
        }
        table.innerHTML = `
          <table class="data runs-table">
            <thead><tr>
              <th>触发时间</th><th>应用</th><th>触发方式</th><th>分支 / 提交</th>
              <th>镜像</th><th>状态</th><th>耗时</th><th>操作</th>
            </tr></thead>
            <tbody>${data.items.map(rowHTML).join('')}</tbody>
          </table>`;
        countEl.textContent = `共 ${data.total} 条`;
        renderPager(data.total);
        table.querySelectorAll('button[data-act]').forEach((btn) => {
          const run = data.items.find((r) => String(r.id) === btn.dataset.id);
          if (!run) return;
          if (btn.dataset.act === 'detail') {
            btn.onclick = () => openRunDetail(run.id, load);
          } else if (btn.dataset.act === 'delete') {
            btn.onclick = () => removeRun(run, load);
          }
        });
      } catch (err) {
        table.innerHTML = `<div class="empty"><div class="icon">⚠️</div>${escapeHTML(err.message)}</div>`;
      }
    }

    function renderPager(total) {
      const pages = Math.max(1, Math.ceil(total / PAGE_SIZE));
      pager.innerHTML = `
        <span class="pager-info muted">第 ${page} / ${pages} 页</span>
        <button class="btn btn-sm" id="runPrev" ${page <= 1 ? 'disabled' : ''}>上一页</button>
        <button class="btn btn-sm" id="runNext" ${page >= pages ? 'disabled' : ''}>下一页</button>`;
      const prev = pager.querySelector('#runPrev');
      const next = pager.querySelector('#runNext');
      if (prev) prev.onclick = () => { page -= 1; load(); };
      if (next) next.onclick = () => { page += 1; load(); };
    }

    projectSel.onchange = () => {
      projectFilter = Number(projectSel.value) || 0;
      page = 1;
      load();
    };
    statusSel.onchange = () => {
      statusFilter = statusSel.value;
      page = 1;
      load();
    };

    const onRun = debounce(() => { if (visible()) load(); }, 500);
    const onRefresh = () => { if (visible()) load(); };
    window.addEventListener('shipyard:run', onRun);
    window.addEventListener('shipyard:refresh', onRefresh);
    window.addEventListener('shipyard:reconnect', onRefresh);

    await load();
    return () => {
      window.removeEventListener('shipyard:run', onRun);
      window.removeEventListener('shipyard:refresh', onRefresh);
      window.removeEventListener('shipyard:reconnect', onRefresh);
    };
  },
};

function rowHTML(r) {
  const running = r.status === 'running' || r.status === 'queued';
  const trigger = r.trigger === 'webhook' ? 'Webhook' : '手动';
  const commit = r.commit_sha
    ? `<div class="mono">${escapeHTML(shortSHA(r.commit_sha))}</div><div class="cell-sub ellipsis" title="${escapeHTML(r.commit_message || '')}">${escapeHTML(r.commit_message || '')}</div>`
    : '<span class="muted">-</span>';
  return `
    <tr>
      <td data-label="触发时间" class="mono">${formatTime(r.created_at)}</td>
      <td data-label="应用"><span class="ellipsis" title="${escapeHTML(r.project_name)}">${escapeHTML(r.project_name)}</span></td>
      <td data-label="触发方式"><span class="tag">${trigger}</span></td>
      <td data-label="分支 / 提交"><div class="cell-stack"><span class="tag">${escapeHTML(r.ref || '-')}</span>${commit}</div></td>
      <td data-label="镜像"><span class="mono ellipsis" title="${escapeHTML(r.image_ref || '')}">${escapeHTML(r.image_ref || '-')}</span></td>
      <td data-label="状态">${runStatusBadge(r.status)}</td>
      <td data-label="耗时" class="mono">${running ? '-' : formatDuration(r.duration_ms)}</td>
      <td data-label="操作" class="actions-cell">
        <div class="actions">
          <button class="btn btn-sm" type="button" data-act="detail" data-id="${r.id}">详情</button>
          <button class="btn btn-sm btn-danger" type="button" data-act="delete" data-id="${r.id}" ${running ? 'disabled' : ''}>删除</button>
        </div>
      </td>
    </tr>`;
}

async function removeRun(run, onDone) {
  const ok = await confirmDialog({
    title: '删除构建记录',
    content: `删除构建记录 #${run.id}？仅删除历史与日志，不影响已构建镜像和运行中的容器。`,
    danger: true,
    confirmText: '删除',
  });
  if (!ok) return;
  try {
    await api.del(`/runs/${run.id}`);
    toast('构建记录已删除', 'success');
    onDone?.();
  } catch (err) {
    toast(err.message, 'error', 5000);
  }
}

// ========== 运行详情 ==========

function openRunDetail(id, onChanged) {
  let current = null;
  let fullLogs = '';
  let logsReady = false;
  let pendingLines = [];

  const body = document.createElement('div');
  body.className = 'detail-root';
  body.innerHTML = `
    <div class="run-detail-head" id="rdHead"></div>
    <dl class="detail-grid" id="rdMeta"></dl>
    <div class="form-section">执行步骤</div>
    <div class="step-list" id="rdSteps"></div>
    <div class="log-head">
      <b>构建日志</b>
      <span class="spacer"></span>
      <button class="btn btn-sm" id="rdDownload" type="button">下载日志</button>
    </div>
    <div class="log-wrap"><div class="log-box" id="rdLog"></div></div>`;

  const $ = (sel) => body.querySelector(sel);

  function renderHead(run) {
    if (!run) return;
    const running = run.status === 'running' || run.status === 'queued';
    $('#rdHead').innerHTML = `
      ${runStatusBadge(run.status)}
      <span class="project">${escapeHTML(run.project_name || '-')}</span>
      <span class="muted" style="font-size:12.5px">#${run.id} · ${run.trigger === 'webhook' ? 'Webhook 触发' : '手动触发'}</span>
      <span class="spacer" style="flex:1"></span>
      <span class="muted mono">${running ? '执行中…' : formatDuration(run.duration_ms)}</span>`;
  }

  function renderMeta(run) {
    if (!run) return;
    const rows = [
      ['触发时间', formatTime(run.created_at)],
      ['开始时间', formatTime(run.started_at || run.created_at)],
      ['结束时间', run.finished_at ? formatTime(run.finished_at) : '-'],
      ['分支', run.ref || '-'],
      ['提交', run.commit_sha ? `${escapeHTML(shortSHA(run.commit_sha))}${run.commit_author ? ' · ' + escapeHTML(run.commit_author) : ''}` : '-'],
      ['提交信息', run.commit_message || '-'],
      ['镜像', run.image_ref || '-'],
      ['容器', run.container_name ? `${escapeHTML(run.container_name)}${run.container_id ? ' · ' + escapeHTML(shortSHA(run.container_id)) : ''}` : '-'],
      ['耗时', formatDuration(run.duration_ms)],
    ];
    if (run.error_message) {
      rows.push(['错误', `<span style="color:var(--red)">${escapeHTML(run.error_message)}</span>`]);
    }
    $('#rdMeta').innerHTML = rows
      .map(([k, v]) => `<dt>${k}</dt><dd class="mono">${v}</dd>`)
      .join('');
  }

  function renderSteps(run) {
    if (!run || !Array.isArray(run.steps)) return;
    $('#rdSteps').innerHTML = run.steps.map((step) => {
      const duration = stepDuration(step);
      return `
        <div class="step-item ${escapeHTML(step.status)}">
          <span class="step-dot"></span>
          <div class="step-body">
            <div class="step-title">
              <b>${escapeHTML(step.name)}</b>
              ${runStatusBadge(step.status)}
              ${duration ? `<span class="step-time">${duration}</span>` : ''}
            </div>
            ${step.message ? `<div class="step-msg">${escapeHTML(step.message)}</div>` : ''}
          </div>
        </div>`;
    }).join('');
  }

  function stepDuration(step) {
    if (!step.started_at) return '';
    const start = new Date(step.started_at).getTime();
    const end = step.finished_at ? new Date(step.finished_at).getTime() : Date.now();
    if (Number.isNaN(start) || Number.isNaN(end) || end < start) return '';
    return formatDuration(end - start);
  }

  function appendLine(line) {
    if (!line) return;
    if (!logsReady) {
      pendingLines.push(line);
      return;
    }
    const box = $('#rdLog');
    if (!box) return;
    const nearBottom = box.scrollTop + box.clientHeight >= box.scrollHeight - 40;
    const div = document.createElement('div');
    div.className = 'log-line';
    div.textContent = line;
    box.appendChild(div);
    while (box.childElementCount > MAX_LOG_LINES) box.firstElementChild.remove();
    if (nearBottom) box.scrollTop = box.scrollHeight;
  }

  function renderLogs(text) {
    const box = $('#rdLog');
    box.innerHTML = '';
    const lines = String(text || '').split('\n').filter((line) => line.length > 0);
    const shown = lines.slice(-MAX_LOG_LINES);
    if (lines.length > MAX_LOG_LINES) {
      const hint = document.createElement('div');
      hint.className = 'log-hint';
      hint.textContent = `仅显示最后 ${MAX_LOG_LINES} 行，共 ${lines.length} 行；完整内容请下载日志`;
      box.appendChild(hint);
    }
    shown.forEach((line) => {
      const div = document.createElement('div');
      div.className = 'log-line';
      div.textContent = line;
      box.appendChild(div);
    });
    logsReady = true;
    const buffered = pendingLines;
    pendingLines = [];
    buffered.forEach((line) => appendLine(line));
    box.scrollTop = box.scrollHeight;
  }

  async function refreshLogs() {
    logsReady = false;
    try {
      const run = await api.get(`/runs/${id}`);
      current = run;
      fullLogs = run.logs || '';
      renderHead(run);
      renderMeta(run);
      renderSteps(run);
      renderLogs(fullLogs);
      onChanged?.();
    } catch {
      // 记录被删除或短暂断线时保留已展示内容。
      logsReady = true;
      pendingLines = [];
    }
  }

  function onLog(e) {
    if (Number(e.detail?.run_id) !== Number(id)) return;
    appendLine(e.detail.line);
  }

  function onRunUpdate(e) {
    const run = e.detail;
    if (Number(run?.id) !== Number(id)) return;
    current = { ...(current || {}), ...run };
    renderHead(current);
    renderMeta(current);
    renderSteps(current);
    // 终态时重新拉取详情，补齐断线期间可能漏掉的持久化日志。
    if (run.status === 'success' || run.status === 'failed') refreshLogs();
  }

  function onReconnect() {
    refreshLogs();
  }

  openModal({
    title: `构建详情 #${id}`,
    body,
    wide: true,
    fullscreen: true,
    onClose: () => {
      window.removeEventListener('shipyard:log', onLog);
      window.removeEventListener('shipyard:run', onRunUpdate);
      window.removeEventListener('shipyard:reconnect', onReconnect);
    },
  });
  window.addEventListener('shipyard:log', onLog);
  window.addEventListener('shipyard:run', onRunUpdate);
  window.addEventListener('shipyard:reconnect', onReconnect);

  $('#rdDownload').onclick = () => {
    downloadText(`run-${id}.log`, fullLogs || '');
  };

  (async () => {
    try {
      const run = await api.get(`/runs/${id}`);
      current = run;
      fullLogs = run.logs || '';
      renderHead(run);
      renderMeta(run);
      renderSteps(run);
      renderLogs(fullLogs);
    } catch (err) {
      body.innerHTML = `<div class="empty"><div class="icon">⚠️</div>${escapeHTML(err.message)}</div>`;
    }
  })();
}
