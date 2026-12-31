// 应用外壳：登录引导、hash 路由、侧边导航、全局 SSE 接线与运行完成提示。
import { connectSSE } from './sse.js';
import { setUnauthorizedHandler, getToken } from './api.js';
import { fetchMe, logout, resetSession, user } from './auth.js';
import { toast, escapeHTML } from './ui.js';
import { renderLogin } from './views/login.js';
import { projectsView } from './views/projects.js';
import { runsView } from './views/runs.js';

const routes = [
  { path: '/projects', title: '应用管理', view: projectsView },
  { path: '/runs', title: '构建记录', view: runsView },
];

const navIcons = { '/projects': '⚓', '/runs': '🧾' };
let activeCleanup = null;
let sseConn = null;
let loginVisible = false;
let loginCleanup = null;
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

function renderUserBlock() {
  const current = user();
  if (current) {
    document.getElementById('userName').textContent = current.username || '-';
  }
}

async function mountView() {
  if (loginVisible) return;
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
  document.getElementById('logoutBtn').onclick = handleLogout;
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

// teardownShell 拆除实时连接与当前视图，登录页不保留任何业务数据。
function teardownShell() {
  if (sseConn) {
    sseConn.close();
    sseConn = null;
  }
  if (typeof activeCleanup === 'function') {
    activeCleanup();
    activeCleanup = null;
  }
  runStatusCache.clear();
}

// showLogin 切到登录页：清会话、清导航，再渲染登录卡片。
function showLogin(message) {
  const alreadyVisible = loginVisible;
  loginVisible = true;
  teardownShell();
  resetSession();
  document.getElementById('nav').innerHTML = '';
  const content = document.getElementById('content');
  if (!alreadyVisible) {
    content.innerHTML = '';
    loginCleanup = renderLogin(content, async () => {
      await enterShell();
    });
    if (message) toast(message, 'info');
  }
}

// enterShell 登录成功后进入主界面：恢复布局、渲染导航、拉首屏数据并建立 SSE。
async function enterShell() {
  loginVisible = false;
  if (typeof loginCleanup === 'function') {
    loginCleanup();
    loginCleanup = null;
  }
  document.body.classList.remove('auth-screen');
  renderUserBlock();
  renderNav();
  await mountView();
  bindSSE();
}

async function handleLogout() {
  try {
    await logout();
  } catch {
    /* 网络异常也以本地清会话为准 */
  }
  showLogin('已退出登录');
}

async function bootstrap() {
  bindShell();
  // 任一请求 401：清会话并回到登录页，避免后续请求继续 401 刷屏。
  setUnauthorizedHandler(() => showLogin('登录已失效，请重新登录'));

  if (!getToken()) {
    showLogin();
    return;
  }
  try {
    await fetchMe();
    await enterShell();
  } catch {
    // 令牌失效由统一 401 处理；其他异常也回到登录页，避免停留在空白界面。
    showLogin();
  }
}

bootstrap();
