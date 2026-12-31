// 应用管理：项目卡片、创建/编辑表单、Webhook 信息与手动构建。
import { api } from '../api.js';
import {
  openModal, confirmDialog, toast, escapeHTML, formatTime,
  copyText, debounce, runStatusBadge,
} from '../ui.js';

let keyword = '';

export const projectsView = {
  async render(el) {
    el.innerHTML = `
      <div class="panel">
        <div class="panel-head">
          <div class="title">应用</div>
          <div class="spacer"></div>
          <input id="projectSearch" class="list-search" placeholder="搜索名称 / 仓库 / 镜像" autocomplete="off" />
          <span class="muted list-count" id="projectCount"></span>
          <button class="btn btn-primary" id="btnNewProject" type="button">＋ 新建应用</button>
        </div>
        <div class="panel-body">
          <div id="projectGrid" class="project-grid"><div class="loading">加载中…</div></div>
        </div>
      </div>`;

    const grid = el.querySelector('#projectGrid');
    const count = el.querySelector('#projectCount');
    const search = el.querySelector('#projectSearch');
    let projects = [];

    const visible = () => el.isConnected;

    const reload = async () => {
      try {
        projects = await api.get('/projects');
        renderGrid();
      } catch (err) {
        grid.innerHTML = `<div class="empty"><div class="icon">⚠️</div>${escapeHTML(err.message)}</div>`;
      }
    };

    function filtered() {
      if (!keyword) return projects;
      return projects.filter((p) => [p.name, p.repo_url, p.image_repo, p.container_name]
        .some((v) => String(v || '').toLowerCase().includes(keyword)));
    }

    function renderGrid() {
      const list = filtered();
      count.textContent = `共 ${list.length} 个应用`;
      if (!list.length) {
        grid.innerHTML = projects.length
          ? '<div class="empty"><div class="icon">🔍</div>没有匹配的应用</div>'
          : '<div class="empty"><div class="icon">⚓</div>暂无应用，点击右上角「新建应用」开始</div>';
        return;
      }
      grid.innerHTML = list.map(cardHTML).join('');
    }

    const onRun = debounce(() => { if (visible()) reload(); }, 600);
    const onRefresh = () => { if (visible()) reload(); };
    window.addEventListener('shipyard:run', onRun);
    window.addEventListener('shipyard:refresh', onRefresh);
    window.addEventListener('shipyard:reconnect', onRefresh);

    search.value = keyword;
    search.oninput = debounce(() => {
      keyword = search.value.trim().toLowerCase();
      renderGrid();
    }, 180);
    el.querySelector('#btnNewProject').onclick = () => openProjectModal(null, reload);

    // 事件委托：卡片重建后按钮仍然生效。
    grid.addEventListener('click', async (ev) => {
      const btn = ev.target.closest('button[data-act]');
      if (!btn) return;
      const project = projects.find((p) => String(p.id) === btn.dataset.id);
      if (!project) return;
      const act = btn.dataset.act;
      if (act === 'copy') {
        const ok = await copyText(webhookUrl(project));
        toast(ok ? 'Webhook 地址已复制' : '复制失败，请手动选择', ok ? 'success' : 'error');
        return;
      }
      if (act === 'webhook') {
        openWebhookModal(project);
        return;
      }
      if (act === 'edit') {
        openProjectModal(project, reload);
        return;
      }
      if (act === 'runs') {
        sessionStorage.setItem('shipyard.runProject', String(project.id));
        location.hash = '#/runs';
        return;
      }
      if (act === 'delete') {
        await removeProject(project, reload);
        return;
      }
      if (act === 'build') {
        btn.disabled = true;
        try {
          await api.post(`/projects/${project.id}/runs`);
          toast(`已将「${project.name}」加入构建队列`, 'success');
        } catch (err) {
          toast(err.message, 'error', 5200);
        } finally {
          btn.disabled = false;
        }
      }
    });

    await reload();
    return () => {
      window.removeEventListener('shipyard:run', onRun);
      window.removeEventListener('shipyard:refresh', onRefresh);
      window.removeEventListener('shipyard:reconnect', onRefresh);
      search.oninput = null;
    };
  },
};

function webhookUrl(project) {
  return `${location.origin}/hook/${project.webhook_secret || ''}`;
}

function cardHTML(p) {
  const badge = p.last_run_status
    ? runStatusBadge(p.last_run_status)
    : '<span class="muted" style="font-size:12px">暂无构建</span>';
  const lastRun = p.last_run_at
    ? `最近构建 ${formatTime(p.last_run_at)}`
    : '尚未执行构建';
  return `
    <div class="panel project-card" data-id="${p.id}">
      <div class="project-head">
        <span class="project-name" title="${escapeHTML(p.name)}">${escapeHTML(p.name)}</span>
        <span class="badge ${p.enabled ? 'success' : 'unknown'}">${p.enabled ? '启用' : '停用'}</span>
        <span class="spacer"></span>
        ${badge}
      </div>
      <div class="project-sub ellipsis mono" title="${escapeHTML(p.repo_url)}">${escapeHTML(p.repo_url)}</div>
      <div class="tag-row">
        <span class="tag">🌿 ${escapeHTML(p.branch)}</span>
        ${p.push_enabled ? '<span class="tag">推送镜像</span>' : ''}
        ${p.deploy_enabled ? `<span class="tag">部署 ${escapeHTML(p.container_name)}</span>` : ''}
      </div>
      <div class="project-image">
        <div class="mono ellipsis" title="${escapeHTML(imageHint(p))}">${escapeHTML(imageHint(p))}</div>
        <div class="cell-sub">构建文件 ${escapeHTML(p.dockerfile)} · 上下文 ${p.context_dir === '.' ? '仓库根目录' : escapeHTML(p.context_dir)}</div>
      </div>
      <div class="project-meta">
        <span>${lastRun}</span>
        <span class="spacer"></span>
        <span class="mono">${p.last_run_id ? '#' + p.last_run_id : ''}</span>
      </div>
      <div class="webhook-row">
        <span class="mono ellipsis" title="${escapeHTML(webhookUrl(p))}">${escapeHTML(webhookUrl(p))}</span>
        <button class="btn btn-sm" type="button" data-act="copy" data-id="${p.id}">复制</button>
      </div>
      <div class="project-actions">
        <button class="btn btn-sm btn-primary" type="button" data-act="build" data-id="${p.id}">构建</button>
        <button class="btn btn-sm" type="button" data-act="runs" data-id="${p.id}">记录</button>
        <button class="btn btn-sm" type="button" data-act="webhook" data-id="${p.id}">Webhook</button>
        <button class="btn btn-sm" type="button" data-act="edit" data-id="${p.id}">编辑</button>
        <button class="btn btn-sm btn-danger" type="button" data-act="delete" data-id="${p.id}">删除</button>
      </div>
    </div>`;
}

function imageHint(p) {
  return `${p.image_repo || '未配置镜像'}:${p.tag_template || 'latest'}`;
}

async function removeProject(project, onDone) {
  const ok = await confirmDialog({
    title: '删除应用',
    content: `确认删除「${project.name}」？构建历史会保留，正在运行的任务会被标记失败。`,
    danger: true,
    confirmText: '删除',
  });
  if (!ok) return;
  try {
    await api.del(`/projects/${project.id}`);
    toast('应用已删除', 'success');
    onDone?.();
  } catch (err) {
    toast(err.message, 'error', 5000);
  }
}

// ========== 创建 / 编辑 ==========

function openProjectModal(project, onSaved) {
  const editing = Boolean(project);
  const p = project || {
    enabled: true,
    branch: 'main',
    tag_template: '{short}',
    dockerfile: 'Dockerfile',
    context_dir: '.',
    push_enabled: true,
    deploy_enabled: true,
    restart_policy: 'unless-stopped',
  };

  const body = document.createElement('div');
  body.innerHTML = `
    <div class="form-section">基本信息</div>
    <label class="field"><span>应用名称</span>
      <input id="pfName" maxlength="64" placeholder="例如：官网 API" autocomplete="off" />
    </label>
    <label class="switch" style="margin-bottom:16px">
      <input type="checkbox" id="pfEnabled" /><span class="track"></span>
      <span class="switch-label">启用（停用后 webhook 不再触发）</span>
    </label>

    <div class="form-section">代码源</div>
    <div class="form-grid">
      <label class="field"><span>仓库地址</span>
        <input id="pfRepoURL" class="mono" placeholder="git@github.com:owner/repo.git" autocomplete="off" />
      </label>
      <label class="field"><span>分支</span>
        <input id="pfBranch" class="mono" placeholder="main" autocomplete="off" />
        <span class="hint">填 * 表示接收所有分支</span>
      </label>
      <label class="field"><span>仓库用户名（可选）</span>
        <input id="pfRepoUser" autocomplete="off" placeholder="公开仓库无需填写" />
      </label>
      <label class="field"><span>仓库密码 / 访问令牌</span>
        <input id="pfRepoPass" type="password" autocomplete="new-password" />
        <span class="hint" id="pfRepoPassHint">留空表示沿用已保存凭据</span>
      </label>
    </div>

    <div class="form-section">镜像构建</div>
    <div class="form-grid">
      <label class="field"><span>镜像仓库</span>
        <input id="pfImageRepo" class="mono" placeholder="ghcr.io/owner/app" autocomplete="off" />
      </label>
      <label class="field"><span>标签模板</span>
        <input id="pfTagTemplate" class="mono" placeholder="{short}" autocomplete="off" />
        <span class="hint">可用 {branch} {commit} {short} {date} {time}</span>
      </label>
      <label class="field"><span>Dockerfile</span>
        <input id="pfDockerfile" class="mono" placeholder="Dockerfile" autocomplete="off" />
      </label>
      <label class="field"><span>构建上下文</span>
        <input id="pfContextDir" class="mono" placeholder="." autocomplete="off" />
      </label>
    </div>
    <label class="field"><span>构建参数</span>
      <textarea id="pfBuildArgs" class="mono" rows="3" placeholder="每行一个 KEY=VALUE，例如 NODE_ENV=production"></textarea>
    </label>
    <div class="form-inline-row">
      <label class="field" style="width:220px"><span>目标平台（可选）</span>
        <input id="pfPlatform" class="mono" placeholder="linux/amd64" autocomplete="off" />
      </label>
      <label class="switch"><input type="checkbox" id="pfNoCache" /><span class="track"></span>
        <span class="switch-label">不使用构建缓存</span>
      </label>
    </div>

    <div class="form-section">镜像推送</div>
    <label class="switch"><input type="checkbox" id="pfPushEnabled" /><span class="track"></span>
      <span class="switch-label">构建成功后推送到镜像仓库</span>
    </label>
    <div class="push-fields" id="pfPushFields">
      <div class="form-grid">
        <label class="field"><span>仓库用户名</span>
          <input id="pfRegistryUser" autocomplete="off" placeholder="私有仓库必填" />
        </label>
        <label class="field"><span>仓库密码 / 令牌</span>
          <input id="pfRegistryPass" type="password" autocomplete="new-password" />
          <span class="hint" id="pfRegistryPassHint">留空表示沿用已保存凭据</span>
        </label>
      </div>
    </div>

    <div class="form-section">容器部署</div>
    <label class="switch"><input type="checkbox" id="pfDeployEnabled" /><span class="track"></span>
      <span class="switch-label">构建完成后重建并启动容器</span>
    </label>
    <div class="deploy-fields" id="pfDeployFields">
      <div class="form-grid">
        <label class="field"><span>容器名称</span>
          <input id="pfContainerName" class="mono" placeholder="默认取应用名" autocomplete="off" />
        </label>
        <label class="field"><span>重启策略</span>
          <select id="pfRestartPolicy">
            <option value="unless-stopped">unless-stopped</option>
            <option value="always">always</option>
            <option value="on-failure">on-failure</option>
            <option value="no">no</option>
          </select>
        </label>
      </div>
      <label class="field"><span>网络（可选）</span>
        <textarea id="pfNetworks" class="mono" rows="2" placeholder="每行一个，例如 bridge"></textarea>
        <span class="hint">可填多个网络，第一个作为主网络，其余在容器创建后依次接入</span>
      </label>
      <label class="field"><span>端口映射</span>
        <textarea id="pfPorts" class="mono" rows="3" placeholder="每行一个，例如 8080:80"></textarea>
      </label>
      <label class="field"><span>环境变量</span>
        <textarea id="pfEnv" class="mono" rows="3" placeholder="每行一个 KEY=VALUE，例如 TZ=Asia/Shanghai"></textarea>
      </label>
      <label class="field"><span>目录挂载</span>
        <textarea id="pfBinds" class="mono" rows="3" placeholder="每行一个，例如 /data/app:/app/data"></textarea>
      </label>
    </div>

    <div id="pfWebhookSection" hidden>
      <div class="form-section">Webhook</div>
      <div class="webhook-box">
        <input id="pfWebhookURL" class="mono" readonly />
        <div class="webhook-actions">
          <button class="btn btn-sm" id="pfCopyWebhook" type="button">复制地址</button>
          <button class="btn btn-sm btn-danger" id="pfResetSecret" type="button">重置密钥</button>
        </div>
        <div class="hint">支持 GitHub / GitLab / Gitea push 事件与自定义 JSON，配置说明见卡片上的「Webhook」。</div>
      </div>
    </div>`;

  const footer = document.createElement('div');
  footer.style.display = 'flex';
  footer.style.gap = '10px';
  footer.innerHTML = `
    <button class="btn" type="button" data-act="cancel">取消</button>
    <button class="btn btn-primary" type="button" data-act="save">保存</button>`;

  const $ = (sel) => body.querySelector(sel);
  const modal = openModal({
    title: editing ? `编辑应用 · ${project.name}` : '新建应用',
    body,
    footer,
    wide: true,
  });

  // 回填。
  $('#pfName').value = p.name || '';
  $('#pfEnabled').checked = p.enabled !== false;
  $('#pfRepoURL').value = p.repo_url || '';
  $('#pfBranch').value = p.branch || 'main';
  $('#pfRepoUser').value = p.repo_username || '';
  $('#pfImageRepo').value = p.image_repo || '';
  $('#pfTagTemplate').value = p.tag_template || '{short}';
  $('#pfDockerfile').value = p.dockerfile || 'Dockerfile';
  $('#pfContextDir').value = p.context_dir || '.';
  $('#pfBuildArgs').value = Object.entries(p.build_args || {}).map(([k, v]) => `${k}=${v}`).join('\n');
  $('#pfPlatform').value = p.platform || '';
  $('#pfNoCache').checked = Boolean(p.no_cache);
  $('#pfPushEnabled').checked = p.push_enabled !== false;
  $('#pfRegistryUser').value = p.registry_username || '';
  $('#pfDeployEnabled').checked = p.deploy_enabled !== false;
  $('#pfContainerName').value = p.container_name || '';
  $('#pfNetworks').value = (p.networks || []).join('\n');
  $('#pfRestartPolicy').value = p.restart_policy || 'unless-stopped';
  $('#pfPorts').value = (p.ports || []).join('\n');
  $('#pfEnv').value = (p.env || []).join('\n');
  $('#pfBinds').value = (p.binds || []).join('\n');
  if (p.has_repo_password) $('#pfRepoPassHint').textContent = '已保存凭据，留空保持不变';
  if (p.has_registry_password) $('#pfRegistryPassHint').textContent = '已保存凭据，留空保持不变';

  const syncPush = () => { $('#pfPushFields').hidden = !$('#pfPushEnabled').checked; };
  const syncDeploy = () => { $('#pfDeployFields').hidden = !$('#pfDeployEnabled').checked; };
  $('#pfPushEnabled').onchange = syncPush;
  $('#pfDeployEnabled').onchange = syncDeploy;
  syncPush();
  syncDeploy();

  if (editing) {
    $('#pfWebhookSection').hidden = false;
    $('#pfWebhookURL').value = webhookUrl(project);
    $('#pfCopyWebhook').onclick = async () => {
      const ok = await copyText($('#pfWebhookURL').value);
      toast(ok ? 'Webhook 地址已复制' : '复制失败，请手动选择', ok ? 'success' : 'error');
    };
    $('#pfResetSecret').onclick = async () => {
      const confirmed = await confirmDialog({
        title: '重置 Webhook 密钥',
        content: '重置后旧地址立即失效，需要在各平台更新 Webhook 地址。确认继续？',
        danger: true,
        confirmText: '重置',
      });
      if (!confirmed) return;
      try {
        const updated = await api.post(`/projects/${project.id}/secret`);
        project.webhook_secret = updated.webhook_secret;
        $('#pfWebhookURL').value = webhookUrl(project);
        toast('Webhook 密钥已重置', 'success');
        onSaved?.();
      } catch (err) {
        toast(err.message, 'error', 5000);
      }
    };
  }

  const cancelBtn = footer.querySelector('[data-act=cancel]');
  const saveBtn = footer.querySelector('[data-act=save]');
  cancelBtn.onclick = () => modal.close();

  saveBtn.onclick = async () => {
    const payload = collectProjectInput($);
    if (!payload.name) return toast('请填写应用名称', 'error');
    if (!payload.repo_url) return toast('请填写仓库地址', 'error');
    if (!payload.image_repo) return toast('请填写镜像仓库', 'error');
    saveBtn.disabled = true;
    try {
      const saved = editing
        ? await api.put(`/projects/${project.id}`, payload)
        : await api.post('/projects', payload);
      toast(editing ? '应用已更新' : '应用已创建', 'success');
      modal.close();
      onSaved?.(saved);
      if (!editing) openWebhookModal(saved);
    } catch (err) {
      toast(err.message, 'error', 6000);
    } finally {
      saveBtn.disabled = false;
    }
  };
}

function collectProjectInput($) {
  return {
    name: $('#pfName').value.trim(),
    enabled: $('#pfEnabled').checked,
    repo_url: $('#pfRepoURL').value.trim(),
    branch: $('#pfBranch').value.trim() || 'main',
    repo_username: $('#pfRepoUser').value.trim(),
    repo_password: $('#pfRepoPass').value,
    image_repo: $('#pfImageRepo').value.trim(),
    tag_template: $('#pfTagTemplate').value.trim() || '{short}',
    dockerfile: $('#pfDockerfile').value.trim() || 'Dockerfile',
    context_dir: $('#pfContextDir').value.trim() || '.',
    build_args: parseKV($('#pfBuildArgs').value),
    platform: $('#pfPlatform').value.trim(),
    no_cache: $('#pfNoCache').checked,
    push_enabled: $('#pfPushEnabled').checked,
    registry_username: $('#pfRegistryUser').value.trim(),
    registry_password: $('#pfRegistryPass').value,
    deploy_enabled: $('#pfDeployEnabled').checked,
    container_name: $('#pfContainerName').value.trim(),
    ports: parseLines($('#pfPorts').value),
    env: parseLines($('#pfEnv').value),
    binds: parseLines($('#pfBinds').value),
    networks: parseLines($('#pfNetworks').value),
    restart_policy: $('#pfRestartPolicy').value,
  };
}

function parseKV(text) {
  const out = {};
  String(text || '').split('\n').forEach((line) => {
    const value = line.trim();
    if (!value) return;
    const idx = value.indexOf('=');
    if (idx < 0) {
      out[value] = '';
      return;
    }
    const key = value.slice(0, idx).trim();
    if (key) out[key] = value.slice(idx + 1).trim();
  });
  return out;
}

function parseLines(text) {
  return String(text || '')
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean);
}

// ========== Webhook 说明 ==========

function openWebhookModal(project) {
  const url = webhookUrl(project);
  const branchLine = project.branch && project.branch !== '*'
    ? `,\n  "branch": "${project.branch}"`
    : '';
  const curl = `curl -X POST '${url}' \\\n  -H 'Content-Type: application/json' \\\n  -d '{"message": "manual trigger"${branchLine}}'`;
  const body = document.createElement('div');
  body.innerHTML = `
    <label class="field"><span>Webhook 地址</span>
      <input id="whURL" class="mono" readonly value="${escapeHTML(url)}" />
    </label>
    <div class="webhook-actions" style="margin:-4px 0 16px">
      <button class="btn btn-sm btn-primary" id="whCopy" type="button">复制地址</button>
      <button class="btn btn-sm" id="whCopyCurl" type="button">复制 curl</button>
    </div>

    <div class="form-section">自定义触发</div>
    <pre class="code-block">${escapeHTML(curl)}</pre>

    <div class="form-section">平台配置</div>
    <ul class="hint-list">
      <li><b>GitHub</b>：Settings → Webhooks → Add webhook，Payload URL 填上面的地址，Content type 选 <code>application/json</code>，事件选 push；Secret 可填该应用的 Webhook 密钥做签名校验。</li>
      <li><b>GitLab</b>：Settings → Webhooks，URL 填上面的地址，Trigger 选 Push events；Secret token 可填该应用的 Webhook 密钥。</li>
      <li><b>Gitea</b>：Settings → Webhooks → 添加 Gitea Webhook，目标地址填上面的地址。</li>
      <li>分支与「${escapeHTML(project.branch || '*')}」不匹配、非 push 事件或应用停用时，服务会返回 ignored 而不会构建。</li>
      <li>地址中的密钥等同触发凭据，请勿公开；泄露后可在编辑弹窗重置。</li>
    </ul>`;
  openModal({ title: `Webhook · ${project.name}`, body, wide: true });
  body.querySelector('#whCopy').onclick = async () => {
    const ok = await copyText(url);
    toast(ok ? 'Webhook 地址已复制' : '复制失败，请手动选择', ok ? 'success' : 'error');
  };
  body.querySelector('#whCopyCurl').onclick = async () => {
    const ok = await copyText(curl);
    toast(ok ? 'curl 命令已复制' : '复制失败，请手动选择', ok ? 'success' : 'error');
  };
}
