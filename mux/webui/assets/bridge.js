// 在网页里实现 Wails 提供给前端的 window.go 和 window.runtime，由服务端注入到页面最前面。
(() => {
  const boot = __BOOT__;
  const url = path => boot.prefix + path;
  // 用 getRandomValues 而不是 randomUUID：后者在 http 地址下不可用。
  const page = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('');

  // ---- 连接 ----
  const listeners = new Map(); // 事件名 -> Set<{ callback, left }>
  let socket = null;
  let lastSeq = 0;
  let retry = 0;
  let onReady = [];

  // after 只在断线重连时填写，用来补发错过的事件；平时新增监听不应收到以前的事件。
  const subscribe = (after = 0) => {
    if (socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'subscribe', names: [...listeners.keys()], after }));
    }
  };
  const answer = (id, ok, value = '') => {
    if (socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'dialog-result', id, result: { ok, value } }));
      return true;
    }
    return false;
  };
  const toLogin = () => location.replace(url('login'));

  const connect = () => {
    socket = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${url('socket')}?page=${page}`);
    socket.onopen = () => {
      retry = 0;
      subscribe(lastSeq);
      onReady.splice(0).forEach(resolve => resolve());
    };
    socket.onmessage = ({ data }) => {
      const message = JSON.parse(data);
      if (message.type === 'event') {
        if (message.seq <= lastSeq) return;
        lastSeq = message.seq;
        dispatch(message.name, message.data);
      } else if (message.type === 'subscribed') {
        // 服务重启后序号会重新开始，所以总是以服务器的为准。
        lastSeq = message.seq;
      } else if (message.type === 'dialog') {
        showDialog(message.dialog);
      } else if (message.type === 'dialog-closed') {
        dialogs.get(message.id)?.remove();
      } else if (message.type === 'download') {
        const link = document.createElement('a');
        link.href = message.url;
        link.download = message.name;
        link.click();
      }
    };
    socket.onclose = async () => {
      // WebSocket 不会告诉我们是不是登录失效，要另外问一次。
      const response = await fetch(url('bridge.js'), { method: 'GET', cache: 'no-store' }).catch(() => null);
      if (response?.status === 401) return toLogin();
      setTimeout(connect, Math.min(500 * 2 ** retry++, 10000));
    };
  };
  const connected = () => socket?.readyState === WebSocket.OPEN
    ? Promise.resolve()
    : new Promise(resolve => onReady.push(resolve));

  // ---- window.go ----
  const send = async (method, args) => {
    await connected();
    let response;
    try {
      response = await fetch(url(`rpc/${method}`), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Mux-Page': page },
        body: JSON.stringify(args.map(value => value === undefined ? null : value)),
      });
    } catch {
      throw '和服务器的连接断开了，请稍后再试';
    }
    if (response.status === 401) {
      toLogin();
      throw '登录已失效';
    }
    const body = await response.json().catch(() => ({ error: `服务器返回了 HTTP ${response.status}` }));
    // Wails 失败时抛出的是字符串，保持一致。
    if (body.error !== undefined) throw body.error;
    return body.result ?? null;
  };
  window.go = { main: { App: Object.fromEntries(boot.methods.map(name => [name, (...args) => send(name, args)])) } };

  // ---- window.runtime ----
  const dispatch = (name, data) => {
    for (const listener of [...(listeners.get(name) || [])]) {
      if (listener.left > 0 && --listener.left === 0) remove(name, listener);
      try { listener.callback(...data); } catch (error) { console.error(error); }
    }
  };
  const remove = (name, listener) => {
    const set = listeners.get(name);
    if (!set?.delete(listener) || set.size) return;
    listeners.delete(name);
    subscribe();
  };
  const copyFallback = text => {
    const area = document.createElement('textarea');
    area.value = text;
    area.style.cssText = 'position:fixed;opacity:0';
    document.body.append(area);
    area.select();
    const copied = document.execCommand('copy');
    area.remove();
    return copied;
  };
  const runtime = {
    EventsOnMultiple(name, callback, left) {
      const listener = { callback, left };
      const isNew = !listeners.has(name);
      if (isNew) listeners.set(name, new Set());
      listeners.get(name).add(listener);
      if (isNew) subscribe();
      return () => remove(name, listener);
    },
    EventsOff(...names) {
      names.forEach(name => listeners.delete(name));
      subscribe();
    },
    EventsOffAll() {
      listeners.clear();
      subscribe();
    },
    EventsEmit: (name, ...data) => dispatch(name, data),
    Environment: async () => ({ ...boot.environment }),
    BrowserOpenURL(target) {
      if (/^https?:/i.test(target)) window.open(target, '_blank', 'noopener');
    },
    ClipboardSetText: async text => {
      try { await navigator.clipboard.writeText(text); return true; } catch { return copyFallback(text); }
    },
    ClipboardGetText: async () => navigator.clipboard?.readText().catch(() => '') ?? '',
    WindowReload: () => location.reload(),
    WindowReloadApp: () => location.reload(),
    WindowSetTitle: title => { document.title = title; },
    WindowGetSize: async () => ({ w: innerWidth, h: innerHeight }),
    WindowGetPosition: async () => ({ x: 0, y: 0 }),
    WindowIsNormal: async () => true,
    WindowIsMaximised: async () => false,
    WindowIsMinimised: async () => false,
    WindowIsFullscreen: async () => false,
  };
  for (const level of ['Print', 'Trace', 'Debug', 'Info', 'Warning', 'Error', 'Fatal']) {
    runtime[`Log${level}`] = message => console[{ Warning: 'warn', Error: 'error', Fatal: 'error' }[level] || 'log'](message);
  }
  // 最小化、置顶、退出等只对桌面窗口有意义，在网页里什么都不做。
  window.runtime = new Proxy(runtime, { get: (target, name) => name in target ? target[name] : () => undefined });

  // ---- 对话框 ----
  const dialogs = new Map();
  const element = (tag, props = {}, ...children) => {
    const node = Object.assign(document.createElement(tag), props);
    node.append(...children);
    return node;
  };
  const style = `
    .bmux-dialog { margin: auto; border: 0; padding: 0; border-radius: 16px; width: min(440px, calc(100vw - 32px)); background: var(--color-bg-surface, #fff); color: var(--color-text-primary, #1e293b); box-shadow: 0 20px 60px rgba(0,0,0,.25); font-size: 14px; }
    .bmux-dialog::backdrop { background: rgba(15,23,42,.45); }
    .bmux-dialog form { padding: 24px; display: grid; gap: 14px; }
    .bmux-dialog h2 { margin: 0; font-size: 17px; font-weight: 600; }
    .bmux-dialog p { margin: 0; white-space: pre-wrap; line-height: 1.6; color: var(--color-text-secondary, #475569); }
    .bmux-dialog input { width: 100%; padding: 8px 10px; border: 1px solid var(--color-border-default, #cbd5e1); border-radius: 10px; background: transparent; color: inherit; font: inherit; }
    .bmux-dialog progress { width: 100%; }
    .bmux-dialog .bmux-actions { display: flex; justify-content: flex-end; gap: 10px; }
    .bmux-dialog button { height: 36px; padding: 0 16px; border-radius: 10px; border: 1px solid var(--color-border-default, #cbd5e1); background: transparent; color: inherit; font: inherit; cursor: pointer; }
    .bmux-dialog button.bmux-primary { background: #1e293b; border-color: #1e293b; color: #fff; }
    .bmux-dialog button:disabled { opacity: .5; cursor: default; }
    .bmux-dialog .bmux-error { color: #dc2626; }`;

  const upload = (dialogID, file, onProgress) => new Promise((resolve, reject) => {
    const request = new XMLHttpRequest(); // fetch 拿不到上传进度
    request.open('POST', `${url('upload')}?dialog=${encodeURIComponent(dialogID)}&name=${encodeURIComponent(file.name)}`);
    request.setRequestHeader('X-Mux-Page', page);
    request.upload.onprogress = event => onProgress(event.loaded);
    request.onload = () => {
      if (request.status === 200) return resolve();
      try { reject(JSON.parse(request.responseText).error); } catch { reject(`上传失败：HTTP ${request.status}`); }
    };
    request.onerror = () => reject('上传中断，请重试');
    request.send(file);
  });

  const showDialog = dialog => {
    if (dialogs.has(dialog.id)) return;
    const error = element('p', { className: 'bmux-error' });
    const form = element('form', { method: 'dialog' }, element('h2', { textContent: dialog.title || 'BrowserMux' }));
    const box = element('dialog', { className: 'bmux-dialog' }, element('style', { textContent: style }), form);
    const actions = element('div', { className: 'bmux-actions' });
    const button = (text, primary, onClick) => {
      const node = element('button', { type: 'button', textContent: text, className: primary ? 'bmux-primary' : '', onclick: onClick });
      actions.append(node);
      return node;
    };
    const finish = (ok, value) => {
      if (!answer(dialog.id, ok, value)) {
        error.textContent = '连接断开，正在重连，请稍后再试';
        return;
      }
      box.remove();
    };
    const originalRemove = box.remove.bind(box);
    box.remove = () => { dialogs.delete(dialog.id); originalRemove(); };
    box.addEventListener('cancel', event => { event.preventDefault(); finish(false); });

    if (dialog.message) form.append(element('p', { textContent: dialog.message }));
    if (dialog.kind === 'open-file') {
      const patterns = (dialog.filters || []).flatMap(filter => filter.pattern.split(';')).map(item => item.trim());
      const accept = patterns.some(item => item === '*' || item === '*.*') ? '' : patterns.map(item => item.replace(/^\*/, '')).join(',');
      const input = element('input', { type: 'file', multiple: Boolean(dialog.multiple), accept });
      const progress = element('progress', { hidden: true, value: 0 });
      form.append(element('p', { textContent: '文件会上传到服务器后再处理。' }), input, progress);
      button('取消', false, () => finish(false));
      const confirm = button('上传', true, async () => {
        const files = [...input.files];
        const total = files.reduce((sum, file) => sum + file.size, 0);
        confirm.disabled = input.disabled = true;
        progress.hidden = false;
        progress.max = total || 1;
        error.textContent = '';
        try {
          let done = 0;
          for (const file of files) {
            await upload(dialog.id, file, loaded => { progress.value = done + loaded; });
            done += file.size;
          }
          finish(true);
        } catch (reason) {
          error.textContent = String(reason);
          progress.hidden = true;
          confirm.disabled = input.disabled = false;
        }
      });
      confirm.disabled = true;
      input.onchange = () => { confirm.disabled = !input.files.length; };
    } else if (dialog.kind === 'open-dir') {
      const input = element('input', { type: 'text', value: dialog.default || '', placeholder: '/data/example' });
      const confirm = () => input.value.trim() && finish(true, input.value.trim());
      form.append(element('p', { textContent: '填写服务器上的目录路径。' }), input);
      form.onsubmit = event => { event.preventDefault(); confirm(); };
      button('取消', false, () => finish(false));
      button('确定', true, confirm);
    } else {
      const buttons = dialog.buttons?.length ? dialog.buttons : ['确定'];
      buttons.forEach((text, index) => button(text, index === 0, () => finish(true, text)));
    }
    form.append(error, actions);
    dialogs.set(dialog.id, box);
    document.body.append(box);
    box.showModal();
  };

  connect();
})();
