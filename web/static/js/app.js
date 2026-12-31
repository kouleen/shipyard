// 应用外壳：hash 路由、侧边导航、全局 SSE 接线与运行完成提示。
import { connectSSE } from './sse.js';
import { toast, escapeHTML } from './ui.js';
import { projectsView } from './views/projects.js';
import { runsView } from './views/runs.js';

const routes = [
  { path: '/projects', title: '应用管理', view: projectsView },
  { path: '/runs', title: '构建记录', view: runsView },
];

const navIcons = { '/projects': '⚓', '/runs': '🧾' };
let activeCleanup = null;
let sseConn = null;
// 记录最近一次运行状态，只在 queued/running → success/failed 的跃迁上弹提示，
// 避免页面刷新或重连回放造成重复 toast。
const runStatusCache = new Map();

function currentRoute() {
  const hash = location.hash.replace('#', '');
  return routes.find((r) => r.path === hash) || routes[0];
}

function renderNav() {
  const nav = document.getElementById('nav');
  const route = currentRoute();
  nav.innerHTML = routes
    .map((r) => `
      <div class="nav-item ${r.path === route.path ? 'active' : ''}" data-path="${r.path}">
        <span>${navIcons[r.path]}</span><span>${r.title}</span>
      </div>`)
    .join('');
  nav.querySelectorAll('.nav-item').forEach((el) => {
    el.onclick = () => {
      location.hash = el.dataset.path;
      closeSidebar();
    };
  });
}

async function mountView() {
  if (typeof activeCleanup === 'function') activeCleanup();
  activeCleanup = null;
  const route = currentRoute();
  if (location.hash !== '#' + route.path) location.hash = route.path;
  document.getElementById('pageTitle').textContent = route.title;
  renderNav();
  const el = document.getElementById('content');
  el.innerHTML = '<div class="loading">加载中…</div>';
  try {
    const cleanup = await route.view.render(el);
    activeCleanup = typeof cleanup === 'function' ? cleanup : null;
  } catch (err) {
    el.innerHTML = `<div class="empty"><div class="icon">⚠️</div>${escapeHTML(err.message)}</div>`;
  }
}

function closeSidebar() {
  document.getElementById('sidebar').classList.remove('open');
  document.getElementById('sidebarMask').classList.remove('show');
}

function bindShell() {
  document.getElementById('menuToggle').onclick = () => {
    document.getElementById('sidebar').classList.toggle('open');
    document.getElementById('sidebarMask').classList.toggle('show');
  };
  document.getElementById('sidebarMask').onclick = closeSidebar;
  document.getElementById('topRefresh').onclick = () => {
    window.dispatchEvent(new Event('shipyard:refresh'));
  };
  window.addEventListener('hashchange', mountView);
}

// bindSSE 把实时事件转成 window 自定义事件，视图按需订阅，避免模块循环依赖。
function bindSSE() {
  if (sseConn) return;
  const dot = document.getElementById('sseDot');
  const text = document.getElementById('sseText');
  sseConn = connectSSE({
    status: (online) => {
      dot.className = 'sse-dot ' + (online ? 'online' : 'offline');
      text.textContent = online ? '实时连接正常' : '连接断开，重连中…';
    },
    reconnect: () => window.dispatchEvent(new Event('shipyard:reconnect')),
    runUpdate: (run) => {
      const prev = runStatusCache.get(run.id);
      runStatusCache.set(run.id, run.status);
      if (prev && prev !== run.status && (run.status === 'success' || run.status === 'failed')) {
        const ok = run.status === 'success';
        toast(
          `${ok ? '构建成功' : '构建失败'} · ${run.project_name || '应用'}`,
          ok ? 'success' : 'error',
          5200,
        );
      }
      window.dispatchEvent(new CustomEvent('shipyard:run', { detail: run }));
    },
    runLog: (payload) => {
      window.dispatchEvent(new CustomEvent('shipyard:log', { detail: payload }));
    },
  });
}

function bootstrap() {
  bindShell();
  renderNav();
  mountView();
  bindSSE();
}

bootstrap();
