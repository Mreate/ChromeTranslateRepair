(() => {
  'use strict';
  const token = new URLSearchParams(location.hash.slice(1)).get('t') || '';
  const $ = (id) => document.getElementById(id);
  if (!token) {
    showMessage('管理令牌已丢失，请关闭并重新打开程序。', 'critical');
    return;
  }
  const hostBridge = window.chrome && window.chrome.webview;
  const postHost = (message) => {
    if (hostBridge && typeof hostBridge.postMessage === 'function') {
      hostBridge.postMessage(JSON.stringify(message));
      return true;
    }
    return false;
  };
  const phaseText = {
    idle: ['正在初始化', 'neutral', '正在连接翻译服务…'],
    recovering: ['正在清理', 'warning', '正在检查并恢复上次退出留下的系统状态。'],
    enabling: ['正在开启', 'warning', '正在生成临时证书、选择监听地址并写入 hosts。'],
    enabled: ['翻译已开启', 'good', 'Chrome 的翻译请求现在由本地翻译服务转发到 Edge。'],
    disabling: ['正在关闭', 'warning', '正在恢复 hosts 并移除临时证书和回环地址。'],
    disabled: ['翻译已关闭', 'neutral', '系统状态已恢复，可以安全退出。'],
    faulted: ['需要处理', 'critical', '操作未完成，请查看下方详情后重试。'],
    closed: ['正在退出', 'neutral', '本地服务正在关闭。'],
    external: ['服务运行中', 'good', 'Windows 服务正在管理翻译。']
  };
  let current = null;
  let requestBusy = false;

  function applyTheme(theme) {
    if (theme === 'light' || theme === 'dark') document.documentElement.dataset.theme = theme;
    else delete document.documentElement.dataset.theme;
  }
  const hashParams = new URLSearchParams(location.hash.slice(1));
  const requestedTheme = hashParams.get('theme');
  const savedTheme = localStorage.getItem('ctr-theme');
  if (requestedTheme === 'light' || requestedTheme === 'dark') applyTheme(requestedTheme);
  else if (savedTheme) applyTheme(savedTheme);
  $('theme').addEventListener('click', () => {
    const dark = document.documentElement.dataset.theme === 'dark' ||
      (!document.documentElement.dataset.theme && matchMedia('(prefers-color-scheme: dark)').matches);
    const next = dark ? 'light' : 'dark';
    applyTheme(next);
    localStorage.setItem('ctr-theme', next);
  });

  const minimizeTray = $('minimize-tray');
  minimizeTray.addEventListener('change', () => {
    postHost({ type: 'setTrayPreference', value: minimizeTray.checked });
  });
  const autostart = $('autostart');
  autostart.addEventListener('change', () => {
    action(autostart.checked ? '/api/autostart/enable' : '/api/autostart/disable');
  });
  if (hostBridge && typeof hostBridge.addEventListener === 'function') {
    hostBridge.addEventListener('message', (event) => {
      let message;
      try { message = JSON.parse(event.data); } catch (_) { return; }
      if (message.type === 'trayPreference') {
        minimizeTray.checked = Boolean(message.value);
      } else if (message.type === 'trayPreferenceError') {
        minimizeTray.checked = Boolean(message.value);
        showMessage('无法保存托盘设置，已恢复原设置。', 'warning');
      }
    });
  }

  async function api(path, options = {}) {
    const response = await fetch(path, {
      ...options,
      headers: { Authorization: `Bearer ${token}`, ...(options.headers || {}) },
      cache: 'no-store'
    });
    if (!response.ok) {
      let detail = `${response.status} ${response.statusText}`;
      try { const body = await response.json(); if (body.error) detail = body.error; } catch (_) {}
      throw new Error(detail);
    }
    return response.status === 204 ? null : response.json();
  }

  function showMessage(text, tone = '') {
    const box = $('message');
    box.hidden = !text;
    box.textContent = text || '';
    box.className = `message ${tone}`.trim();
  }

  function render(status) {
    current = status;
    const phase = phaseText[status.phase] || phaseText.idle;
    $('status-label').textContent = phase[0];
    $('status-badge').className = `badge ${phase[1]}`;
    $('status-description').textContent = phase[2];
    const serviceMode = status.mode === 'service';
    const portableMode = Boolean(status.portable);
    const enabled = status.phase === 'enabled' || status.phase === 'external';
    $('address').textContent = status.address ? `https://${status.address}` :
      serviceMode ? '由服务管理' : '未监听';
    $('address-note').textContent = status.ip === '198.18.0.233' ? '公网空间回环别名，通常无需本地网络授权' :
      status.ip ? '回环监听；公共网站可能需要本地网络访问授权' :
      serviceMode ? '服务运行时自动选择可用地址' : '开启后自动选择可用地址';
    $('mode-label').textContent = serviceMode ? 'Windows 服务模式' : portableMode ? '便携模式' : '桌面本地模式';
    $('mode-note').textContent = serviceMode ? '翻译由 Windows 服务管理；关闭界面不会停止服务' :
      portableMode ? '便携版：翻译由当前程序管理，退出时自动清理系统状态' : '由当前桌面程序管理翻译';
    const capabilities = status.capabilities || {};
    const autostartStatus = status.autostart || { enabled: false, supported: false };
    const busy = Boolean(status.busy) || ['enabling', 'disabling', 'recovering'].includes(status.phase);
    $('progress').hidden = !busy;
    $('toggle').disabled = busy || requestBusy || !capabilities.toggle;
    $('recover').hidden = serviceMode;
    $('recover').disabled = busy || requestBusy || !capabilities.recover;
    $('quit').disabled = busy || requestBusy;
    $('toggle').textContent = enabled ? '关闭翻译' : '开启翻译';
    $('preferences-card').hidden = portableMode;
    $('minimize-tray-setting').hidden = portableMode;
    $('autostart-setting').hidden = portableMode || !serviceMode;
    $('minimize-tray').disabled = portableMode;
    if (portableMode) $('minimize-tray').checked = true;
    $('minimize-tray-title').textContent = '关闭窗口时最小化到通知区域';
    $('minimize-tray-note').textContent = '程序继续运行；双击托盘图标恢复，右键托盘图标可退出。';
    if (!requestBusy) $('autostart').checked = Boolean(autostartStatus.enabled);
    $('autostart').disabled = busy || requestBusy || !capabilities.autostart;
    const problem = status.last_error || status.failure || status.cleanup_error || autostartStatus.error || '';
    if (problem) showMessage(problem, status.phase === 'faulted' ? 'critical' : 'warning');
    else showMessage('');
  }

  async function refresh() {
    try {
      const status = await api('/api/status');
      render(status);
      if (document.querySelector('.diagnostics').open) {
        const logs = await api('/api/logs');
        $('logs').textContent = logs.logs || '暂无日志';
      }
    } catch (error) {
      showMessage(`无法连接管理服务：${error.message}`, 'critical');
    }
  }

  async function action(path) {
    if (requestBusy) return;
    requestBusy = true;
    $('toggle').disabled = true;
    $('recover').disabled = true;
    $('autostart').disabled = true;
    try {
      await api(path, { method: 'POST' });
      await refresh();
    } catch (error) {
      showMessage(error.message, 'critical');
    } finally {
      requestBusy = false;
      await refresh();
    }
  }

  $('toggle').addEventListener('click', () => {
    const enabled = current && (current.phase === 'enabled' || current.phase === 'external');
    action(enabled ? '/api/disable' : '/api/enable');
  });
  $('recover').addEventListener('click', () => action('/api/recover'));
  $('quit').addEventListener('click', async () => {
    const serviceMode = current && current.mode === 'service';
    const translationEnabled = current && (current.phase === 'enabled' || current.phase === 'external');
    const message = current && current.portable
      ? '确定退出吗？便携版将关闭本地翻译服务，并自动恢复 hosts、临时证书和回环地址。'
      : serviceMode
        ? translationEnabled
          ? '确定退出吗？退出管理界面不会停止 Windows 服务；如需关闭翻译，请先点击“关闭翻译”。'
          : '确定退出吗？'
        : '确定退出吗？退出后将关闭本地翻译服务，并恢复 hosts、临时证书和回环地址。';
    if (!confirm(message)) return;
    if (postHost({ type: 'exit' })) return;
    try {
      await api('/api/quit', { method: 'POST' });
      setTimeout(() => window.close(), 150);
    } catch (_) {}
  });
  document.querySelector('.diagnostics').addEventListener('toggle', refresh);
  const brand = document.querySelector('.brand');
  if (brand) {
    brand.addEventListener('click', (event) => {
      event.preventDefault();
      refresh();
    });
  }
  refresh();
  setInterval(refresh, 2000);
})();
