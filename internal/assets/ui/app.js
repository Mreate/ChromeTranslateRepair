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
  const serviceText = {
    not_installed: ['未安装', 'neutral'],
    stopped: ['已停止', 'neutral'],
    start_pending: ['正在启动', 'warning'],
    stop_pending: ['正在停止', 'warning'],
    running: ['运行中', 'good'],
    continue_pending: ['正在继续', 'warning'],
    pause_pending: ['正在暂停', 'warning'],
    paused: ['已暂停', 'warning'],
    unknown: ['状态未知', 'warning']
  };
  const phaseText = {
    idle: ['正在初始化', 'neutral', '正在连接本地控制器…'],
    recovering: ['正在清理', 'warning', '正在检查并恢复上次退出留下的系统状态。'],
    enabling: ['正在开启', 'warning', '正在生成临时证书、选择监听地址并写入 hosts。'],
    enabled: ['翻译已开启', 'good', 'Chrome 的翻译请求现在由本地服务转发到 Edge。'],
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
    $('address').textContent = status.address ? `https://${status.address}` : '未监听';
    $('address-note').textContent = status.ip === '198.18.0.233' ? '公网空间回环别名，通常无需本地网络授权' :
      status.ip ? '回环监听；公共网站可能需要本地网络访问授权' : '开启后自动选择可用地址';
    const serviceMode = status.mode === 'service';
    $('mode-label').textContent = serviceMode ? 'Windows 服务模式' : '桌面本地模式';
    $('mode-note').textContent = serviceMode ? '服务拥有翻译；关闭界面不会停止服务' : '由当前桌面程序管理翻译';
    const service = status.service || { state: 'not_installed' };
    const serviceLabel = serviceText[service.state] || serviceText.unknown;
    $('service-state').textContent = serviceLabel[0];
    $('service-state').className = `badge ${serviceLabel[1]}`;
    $('service-note').textContent = serviceMode ?
      'Windows 服务正在运行。停止服务后可切换回桌面本地模式。' :
      service.state === 'not_installed' ?
        '安装不会自动启动服务；启动服务前会先关闭本地翻译。' :
        '启动服务会设为开机自动启动；停止服务会设为手动启动并切回本地模式。';
    const capabilities = status.capabilities || {};
    const autostartStatus = status.autostart || { enabled: false, supported: false };
    const busy = Boolean(status.busy) || ['enabling', 'disabling', 'recovering'].includes(status.phase);
    $('progress').hidden = !busy;
    $('toggle').disabled = busy || requestBusy || !capabilities.toggle;
    $('recover').disabled = busy || requestBusy || !capabilities.recover;
    $('quit').disabled = busy || requestBusy;
    $('toggle').textContent = serviceMode ? '由服务管理' : status.phase === 'enabled' ? '关闭翻译' : '开启翻译';
    if (!requestBusy) $('autostart').checked = Boolean(autostartStatus.enabled);
    $('autostart').disabled = busy || requestBusy || !capabilities.autostart;
    for (const name of ['install', 'start', 'stop', 'restart', 'uninstall']) {
      $(`service-${name}`).disabled = busy || requestBusy || !capabilities[name];
    }
    $('service-stop').textContent = serviceMode && service.state === 'stopped' ? '切换到本地模式' : '停止服务';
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
    for (const name of ['install', 'start', 'stop', 'restart', 'uninstall']) {
      $(`service-${name}`).disabled = true;
    }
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

  $('toggle').addEventListener('click', () => action(current && current.phase === 'enabled' ? '/api/disable' : '/api/enable'));
  $('recover').addEventListener('click', () => action('/api/recover'));
  for (const name of ['install', 'start', 'stop', 'restart', 'uninstall']) {
    $(`service-${name}`).addEventListener('click', () => action(`/api/service/${name}`));
  }
  $('quit').addEventListener('click', async () => {
    if (!confirm('确定退出吗？本地翻译会清理；Windows 服务不受影响。')) return;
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
