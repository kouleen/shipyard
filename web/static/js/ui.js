// 通用 UI 工具：toast、模态框、确认框、格式化与状态徽章。
// 全程不使用原生 alert/confirm，保持交互风格统一。

const modalRoot = () => document.getElementById('modalRoot');
const toastRoot = () => document.getElementById('toastRoot');

export function toast(message, type = 'info', duration = 3200) {
  const el = document.createElement('div');
  el.className = `toast ${type}`;
  el.textContent = message;
  toastRoot().appendChild(el);
  setTimeout(() => {
    el.style.opacity = '0';
    el.style.transition = 'opacity .25s';
    setTimeout(() => el.remove(), 260);
  }, duration);
}

// openModal 返回关闭函数；body 为 DOM 节点或 HTML 字符串。
// fullscreen=true 时在头部 ✕ 之前提供铺满/恢复图标按钮，尺寸完全由 CSS 决定。
export function openModal({ title, body, footer, wide = false, fullscreen = false, onClose }) {
  const mask = document.createElement('div');
  mask.className = 'modal-mask';
  const modal = document.createElement('div');
  modal.className = 'modal' + (wide ? ' wide' : '');

  const head = document.createElement('div');
  head.className = 'modal-head';
  const titleEl = document.createElement('div');
  titleEl.className = 'title';
  titleEl.textContent = title;
  const closeBtn = document.createElement('button');
  closeBtn.className = 'btn btn-ghost btn-sm';
  closeBtn.type = 'button';
  closeBtn.textContent = '✕';
  closeBtn.setAttribute('aria-label', '关闭');

  if (fullscreen) {
    const fsBtn = document.createElement('button');
    fsBtn.type = 'button';
    fsBtn.className = 'btn btn-ghost btn-sm modal-icon-btn';
    const sync = () => {
      const fs = modal.classList.contains('fullscreen');
      fsBtn.innerHTML = fs ? ICON_FS_COMPRESS : ICON_FS_EXPAND;
      fsBtn.title = fs ? '恢复原弹窗尺寸' : '铺满屏幕展示日志';
      fsBtn.setAttribute('aria-label', fs ? '恢复小窗' : '大窗口');
      fsBtn.setAttribute('aria-pressed', String(fs));
    };
    fsBtn.onclick = () => {
      modal.classList.toggle('fullscreen');
      sync();
    };
    sync();
    head.append(titleEl, fsBtn, closeBtn);
  } else {
    head.append(titleEl, closeBtn);
  }

  const bodyEl = document.createElement('div');
  bodyEl.className = 'modal-body';
  if (typeof body === 'string') bodyEl.innerHTML = body;
  else if (body) bodyEl.appendChild(body);

  modal.appendChild(head);
  modal.appendChild(bodyEl);

  const close = () => {
    if (!mask.isConnected) return;
    mask.remove();
    document.removeEventListener('keydown', onKey);
    if (!modalRoot().querySelector('.modal-mask')) {
      document.body.classList.remove('modal-open');
      document.body.style.paddingRight = '';
    }
    onClose?.();
  };
  closeBtn.onclick = close;
  mask.addEventListener('click', (e) => { if (e.target === mask) close(); });
  function onKey(e) { if (e.key === 'Escape') close(); }
  document.addEventListener('keydown', onKey);

  if (footer) {
    const foot = document.createElement('div');
    foot.className = 'modal-foot';
    if (typeof footer === 'string') foot.innerHTML = footer;
    else foot.appendChild(footer);
    modal.appendChild(foot);
  }
  mask.appendChild(modal);
  modalRoot().appendChild(mask);

  const scrollbarWidth = window.innerWidth - document.documentElement.clientWidth;
  document.body.classList.add('modal-open');
  if (scrollbarWidth > 0) document.body.style.paddingRight = `${scrollbarWidth}px`;
  return { close, bodyEl, modal };
}

const ICON_FS_EXPAND = '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 3H5a2 2 0 0 0-2 2v3"/><path d="M21 8V5a2 2 0 0 0-2-2h-3"/><path d="M3 16v3a2 2 0 0 0 2 2h3"/><path d="M16 21h3a2 2 0 0 0 2-2v-3"/></svg>';
const ICON_FS_COMPRESS = '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 3v3a2 2 0 0 1-2 2H3"/><path d="M21 8h-3a2 2 0 0 1-2-2V3"/><path d="M3 16h3a2 2 0 0 1 2 2v3"/><path d="M16 21v-3a2 2 0 0 1 2-2h3"/></svg>';

export function confirmDialog({ title = '确认操作', content = '', danger = false, confirmText = '确认' }) {
  return new Promise((resolve) => {
    const footer = document.createElement('div');
    footer.style.display = 'flex';
    footer.style.gap = '10px';
    const cancelBtn = document.createElement('button');
    cancelBtn.className = 'btn';
    cancelBtn.type = 'button';
    cancelBtn.textContent = '取消';
    const okBtn = document.createElement('button');
    okBtn.className = 'btn ' + (danger ? 'btn-danger' : 'btn-primary');
    okBtn.type = 'button';
    okBtn.textContent = confirmText;
    footer.append(cancelBtn, okBtn);
    const { close } = openModal({ title, body: `<p style="margin:4px 0;color:var(--text-2)">${escapeHTML(content)}</p>`, footer });
    cancelBtn.onclick = () => { close(); resolve(false); };
    okBtn.onclick = () => { close(); resolve(true); };
  });
}

export function escapeHTML(s) {
  return String(s ?? '').replace(/[&<>"']/g, (ch) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[ch]));
}

export function formatTime(iso) {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '-';
  const pad = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function formatDuration(ms) {
  if (ms === null || ms === undefined) return '-';
  if (ms < 1000) return `${ms} ms`;
  if (ms < 60000) return `${(ms / 1000).toFixed(1)} s`;
  const minutes = Math.floor(ms / 60000);
  const seconds = Math.round((ms % 60000) / 1000);
  return `${minutes}m ${seconds}s`;
}

export function debounce(fn, wait = 300) {
  let timer;
  return (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), wait);
  };
}

export function downloadText(filename, text) {
  const blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

// copyText 优先 Clipboard API，非安全上下文回退到隐藏 textarea。
export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    let copied = false;
    try {
      copied = document.execCommand('copy');
    } catch {
      copied = false;
    }
    ta.remove();
    return copied;
  }
}

const STATUS_META = {
  queued: ['pending', '排队中'],
  running: ['progress', '进行中'],
  success: ['success', '成功'],
  failed: ['failed', '失败'],
  pending: ['pending', '等待'],
  skipped: ['skipped', '跳过'],
};

// runStatusBadge 渲染运行/步骤状态徽章。
export function runStatusBadge(status) {
  const [cls, text] = STATUS_META[status] || ['unknown', status || '未知'];
  return `<span class="badge ${cls}">${text}</span>`;
}

export function shortSHA(sha) {
  if (!sha) return '-';
  return sha.slice(0, 7);
}
