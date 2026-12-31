// 认证状态中心：令牌持久化、当前用户、登录与登出。
import { api, getToken, setToken, clearToken } from './api.js';

let currentUser = null;

export function user() {
  return currentUser;
}

export function isAuthenticated() {
  return !!getToken() && !!currentUser;
}

export async function fetchMe() {
  const data = await api.get('/auth/me');
  currentUser = data.user;
  return currentUser;
}

export async function login(username, password) {
  const data = await api.post('/auth/login', { username, password });
  setToken(data.token);
  currentUser = data.user;
  return currentUser;
}

export async function logout() {
  try {
    await api.post('/auth/logout', {});
  } finally {
    resetSession();
  }
}

export function resetSession() {
  clearToken();
  currentUser = null;
}
