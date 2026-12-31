// 统一后端请求封装：解析 {code,message,data} 包裹，自动注入 Bearer 令牌；
// 401 统一清会话并回到登录页（由 app.js 注册回调）。
const TOKEN_KEY = 'shipyard.token';

let unauthorizedHandler = null;

export function setUnauthorizedHandler(fn) {
  unauthorizedHandler = fn;
}

export function getToken() {
  return localStorage.getItem(TOKEN_KEY) || '';
}

export function setToken(token) {
  if (token) localStorage.setItem(TOKEN_KEY, token);
}

export function clearToken() {
  localStorage.removeItem(TOKEN_KEY);
}

export function handleUnauthorized() {
  clearToken();
  unauthorizedHandler?.();
}

async function request(path, options = {}) {
  const opts = { headers: {}, ...options };
  if (opts.body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(opts.body);
  }
  const token = getToken();
  if (token) opts.headers.Authorization = `Bearer ${token}`;

  const resp = await fetch('/api' + path, opts);
  let payload = null;
  try {
    payload = await resp.json();
  } catch {
    /* 非 JSON 响应交给状态码判断 */
  }
  if (resp.status === 401) {
    // 登录接口自身的 401 是账号密码错误，不能触发「登录失效」流程。
    if (path !== '/auth/login') handleUnauthorized();
    throw new Error(payload?.message || '登录已失效，请重新登录');
  }
  if (!resp.ok || (payload && payload.code !== 0)) {
    throw new Error(payload?.message || `请求失败 (HTTP ${resp.status})`);
  }
  return payload ? payload.data : null;
}

export const api = {
  get: (path) => request(path),
  post: (path, body) => request(path, { method: 'POST', body }),
  put: (path, body) => request(path, { method: 'PUT', body }),
  del: (path) => request(path, { method: 'DELETE' }),
};

// EventSource 无法自定义请求头，SSE 令牌走 access_token 查询参数。
export function eventSourceURL(path) {
  const url = '/api' + path;
  const token = getToken();
  if (!token) return url;
  return url + (path.includes('?') ? '&' : '?') + 'access_token=' + encodeURIComponent(token);
}
