// 登录全屏视图：浅色简约卡片，只用 createElement/textContent 渲染，避免拼接用户输入。
import { login } from '../auth.js';
import { toast } from '../ui.js';

function field(labelText, type, name, placeholder, autocomplete) {
  const label = document.createElement('label');
  label.className = 'field';
  const span = document.createElement('span');
  span.textContent = labelText;
  const input = document.createElement('input');
  input.type = type;
  input.name = name;
  input.placeholder = placeholder || '';
  input.autocomplete = autocomplete || 'off';
  label.append(span, input);
  return { label, input };
}

// renderLogin 在 container 内渲染登录卡片，登录成功后回调 onAuthed。
export function renderLogin(container, onAuthed) {
  container.innerHTML = '';
  document.body.classList.add('auth-screen');

  const screen = document.createElement('div');
  screen.className = 'auth-screen-inner';

  const card = document.createElement('div');
  card.className = 'panel auth-card';

  const brand = document.createElement('div');
  brand.className = 'auth-brand';
  const logo = document.createElement('span');
  logo.className = 'auth-logo';
  logo.textContent = '⚓';
  const title = document.createElement('div');
  title.className = 'auth-title';
  title.textContent = 'Shipyard';
  const subtitle = document.createElement('div');
  subtitle.className = 'auth-subtitle';
  subtitle.textContent = 'Webhook 自动构建发布';
  brand.append(logo, title, subtitle);

  const errorBox = document.createElement('div');
  errorBox.className = 'auth-error';
  errorBox.hidden = true;

  const form = document.createElement('form');
  form.className = 'auth-form';
  const username = field('用户名', 'text', 'username', 'admin', 'username');
  const password = field('密码', 'password', 'password', '请输入管理员密码', 'current-password');
  const submit = document.createElement('button');
  submit.type = 'submit';
  submit.className = 'btn btn-primary auth-submit';
  submit.textContent = '登录';
  form.append(username.label, password.label, submit);

  const hint = document.createElement('div');
  hint.className = 'auth-hint';
  hint.textContent = '初始密码见服务启动日志；忘记密码可设置 SHIPYARD_ADMIN_PASSWORD 后重启服务';

  card.append(brand, errorBox, form, hint);
  screen.appendChild(card);
  container.appendChild(screen);

  function showError(msg) {
    errorBox.textContent = msg;
    errorBox.hidden = !msg;
  }

  form.onsubmit = async (e) => {
    e.preventDefault();
    showError('');
    const user = username.input.value.trim();
    const pass = password.input.value;
    if (!user || !pass) {
      showError('请输入用户名与密码');
      return;
    }
    submit.disabled = true;
    try {
      await login(user, pass);
      toast('登录成功', 'success');
      onAuthed();
    } catch (err) {
      showError(err.message);
    } finally {
      submit.disabled = false;
    }
  };

  username.input.focus();
}
