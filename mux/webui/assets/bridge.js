// 在网页里实现 Wails 提供给前端的 window.go 和 window.runtime，由服务端注入到页面最前面。
(() => {
  const boot = __BOOT__;
  const url = path => boot.prefix + path;
  // 用 getRandomValues 而不是 randomUUID：后者在 http 地址下不可用。
  const randomID = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('');
  const page = randomID();

  // 网页专用的文字，跟随「系统设置 → 语言」。
  const t = (zh, en) => {
    try { return JSON.parse(localStorage.getItem('app_settings')).language === 'en-US' ? en : zh; } catch { return zh; }
  };

  const element = (tag, props = {}, ...children) => {
    const node = Object.assign(document.createElement(tag), props);
    node.append(...children);
    return node;
  };

  // ---- 连接 ----
  const noticeAfter = 2000; // 断开多久后提示。提示之前点的操作先等着，之后点的马上报错
  const firstWait = 5000;   // 刚打开页面时等多久
  const answerWait = 4000;  // 问了服务器这么久没有回音，就当作断开
  const callValid = 3000;   // 调用要在这么久内送到，否则服务器拒绝执行。要比 answerWait 短：报了错的操作不能再执行

  const listeners = new Map(); // 事件名 -> Set<{ callback, left }>
  let socket = null;
  let lastSeq = 0;
  let retry = 0;
  let live = false;       // 连接可用
  let everLive = false;
  let offline = false;    // 已经提示断开
  let waiting = [];       // 等连接可用的 { resolve, reject }，没有 reject 的一直等下去
  let probing = 0;
  let reconnecting = 0;
  let loginBox = null;
  let clock = 0;          // 服务器的时间减去本机的时间
  const calls = new Map(); // 编号 -> 还没有结果的调用

  const banner = {
    node: null,
    show(text) {
      this.hide();
      this.node = element('div', { className: 'bmux-banner', textContent: text });
      this.node.setAttribute('role', 'alert');
      this.node.style = 'position:fixed;z-index:2147483000;top:8px;left:50%;transform:translateX(-50%);box-sizing:border-box;width:max-content;max-width:calc(100vw - 16px);padding:8px 16px;border-radius:10px;background:#b45309;color:#fff;font-size:14px;line-height:1.5;box-shadow:0 6px 20px rgba(0,0,0,.25)';
      document.body.append(this.node);
    },
    hide() { this.node?.remove(); this.node = null; },
  };
  const goOffline = () => {
    offline = true;
    const reason = everLive
      ? t('和服务器的连接断开了，正在重连。现在点的操作不会执行。', 'Disconnected from the server. Reconnecting… Actions won’t run until then.')
      : t('连不上服务器。用了反向代理的话，请检查它有没有转发 WebSocket、有没有保留 Host 请求头。', 'Can’t connect to the server. If it’s behind a reverse proxy, make sure the proxy forwards WebSocket and keeps the Host header.');
    if (!loginBox) banner.show(reason); // 弹着登录框时不是断线，不用再提示
    waiting.filter(item => item.reject).forEach(item => item.reject(notRun()));
    waiting = waiting.filter(item => !item.reject);
    // 确定后端在执行的接着等，重连后问结果；其余的不再等，网络恢复后服务器也会拒绝执行过期的。
    calls.forEach(call => {
      call.request.abort();
      if (!call.accepted) call.fail(unsure());
    });
  };
  let offlineTimer = setTimeout(goOffline, firstWait);

  const notRun = () => t('和服务器的连接断开了，操作没有执行，请等重新连上后再试', 'Disconnected from the server. The action was not run; try again once reconnected');
  const unsure = () => t('和服务器的连接断开了，不确定这次操作有没有执行，请先刷新看看', 'Disconnected from the server. The action may or may not have run; refresh to check');
  // 后台自动刷新之类没有人处理的失败，横幅已经说明了，不要每次都记进通知中心。
  addEventListener('unhandledrejection', event => {
    if (![notRun(), unsure()].includes(String(event.reason))) return;
    event.preventDefault();
    event.stopImmediatePropagation();
  });

  // 没有网页打开时的通知，服务器会留着。记下看到了哪一条，下次打开从那里接着收。
  const seenKey = 'browsermux:seen-notice';
  const seenBefore = Number(localStorage.getItem(seenKey)) || 0;
  const seenNotices = new Set();
  const receiveNotice = message => {
    if (seenNotices.has(message.notice)) return;
    seenNotices.add(message.notice);
    if (message.notice > (Number(localStorage.getItem(seenKey)) || 0)) localStorage.setItem(seenKey, message.notice);
    // 让页面知道是以前发生的：通知里写当时的时间，也不用再弹出来。见 frontend/src/mux/replay.ts。
    if (message.ago > 10000) window.muxReplayedAt = Date.now() - message.ago;
    try { dispatch(message.name, message.data); } finally { delete window.muxReplayedAt; }
  };

  // after 只在断线重连时填写，用来补发错过的事件；平时新增监听不应收到以前的事件。
  const subscribe = (after = 0) => {
    if (socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'subscribe', names: [...listeners.keys()], after, seen: seenBefore }));
    }
  };
  const answer = (id, ok, value = '') => {
    if (!live) return false;
    socket.send(JSON.stringify({ type: 'dialog-result', id, result: { ok, value } }));
    return true;
  };

  // 换网络、休眠、VPN 断开时，浏览器可能很久都不知道连接已经不通，所以主动问。
  const probe = () => {
    if (!live || probing) return;
    const asked = socket;
    asked.send(JSON.stringify({ type: 'ping' }));
    probing = setTimeout(() => { closed(asked); goOffline(); }, answerWait);
  };
  setInterval(probe, 15000);

  const reloadedKey = 'browsermux:reloaded-at';
  const ready = message => {
    // 路上花的时间会让算出来的差值偏小，所以取最大的。每次重连重新算，适应改过的系统时间。
    clock = live ? Math.max(clock, message.now - Date.now()) : message.now - Date.now();
    if (live) return;
    if (offline && !everLive && Date.now() - Number(sessionStorage.getItem(reloadedKey)) > 60000) {
      // 页面内容都没有加载出来，重新加载。网络很慢时每次都连得很晚，不能反复来。
      sessionStorage.setItem(reloadedKey, Date.now());
      return location.reload();
    }
    loginBox?.remove(); // 也可能是在别的窗口里登录的
    loginBox = null;
    live = everLive = true;
    offline = false;
    retry = 0;
    clearTimeout(offlineTimer);
    banner.hide();
    waiting.splice(0).forEach(item => item.resolve());
  };

  const abandon = () => {
    const old = socket;
    socket = null;
    clearTimeout(probing);
    probing = 0;
    if (!old) return;
    old.onopen = old.onmessage = old.onclose = null;
    old.close();
  };
  const closed = from => {
    if (from !== socket) return;
    abandon();
    if (live) {
      live = false;
      offlineTimer = setTimeout(goOffline, noticeAfter);
    }
    reconnecting = setTimeout(connect, Math.min(500 * 2 ** retry++, 10000));
    // WebSocket 不会告诉我们是不是登录失效，要另外问一次。
    fetch(url('bridge.js'), { cache: 'no-store', signal: AbortSignal.timeout(5000) })
      .then(response => { if (response.status === 401) askLogin(response); }, () => {});
  };

  const connect = () => {
    const current = socket = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${url('socket')}?page=${page}`);
    const giveUp = setTimeout(() => closed(current), 10000);
    current.onopen = () => {
      subscribe(lastSeq);
      ask([...calls.keys()].filter(id => !calls.get(id).sending));
    };
    current.onclose = () => { clearTimeout(giveUp); closed(current); };
    current.onmessage = ({ data }) => {
      clearTimeout(probing);
      probing = 0;
      const message = JSON.parse(data);
      if (message.type === 'event' && message.notice) {
        receiveNotice(message);
      } else if (message.type === 'event') {
        if (message.seq <= lastSeq) return;
        lastSeq = message.seq;
        dispatch(message.name, message.data);
      } else if (message.type === 'subscribed') {
        // 服务重启后序号会重新开始，所以总是以服务器的为准。
        lastSeq = message.seq;
        clearTimeout(giveUp);
        ready(message);
      } else if (message.type === 'pong') {
        ready(message);
      } else if (message.type === 'running') {
        const call = calls.get(message.id);
        if (call) call.accepted = true;
      } else if (message.type === 'done') {
        calls.get(message.id)?.finish();
      } else if (message.type === 'lost') {
        calls.get(message.id)?.fail(unsure());
      } else if (message.type === 'dialog') {
        showDialog(message.dialog);
      } else if (message.type === 'dialog-closed') {
        dialogs.get(message.id)?.remove();
      } else if (message.type === 'path') {
        showPath(message.path);
      } else if (message.type === 'download') {
        const link = document.createElement('a');
        link.href = message.url;
        link.download = message.name;
        link.click();
      }
    };
  };
  const connected = async () => {
    if (live) return;
    if (offline) throw notRun();
    await new Promise((resolve, reject) => waiting.push({ resolve, reject }));
  };

  // ---- window.go ----
  // read 取出回复。没有收完就断开时返回 null。
  const read = async response => {
    if (!response) return null;
    if (response.status === 401) {
      askLogin(response);
      throw t('登录已失效，这次操作没有执行，请登录后再试', 'You’re signed out. The action was not run; sign in and try again');
    }
    return response.json().catch(() => response.ok ? null : { error: t(`服务器返回了 HTTP ${response.status}`, `The server returned HTTP ${response.status}`) });
  };
  // 问服务器这几次调用怎么样了，回答是 running、done 或 lost。
  const ask = ids => { if (ids.length) socket.send(JSON.stringify({ type: 'calls', ids })); };

  const post = async (id, call, method, body) => {
    const response = await fetch(url(`rpc/${method}`), {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Mux-Page': page,
        'X-Mux-Call': id,
        // 内容多的，按每秒 50 KB 多留一些时间。
        'X-Mux-Expires': String(Math.round(Date.now() + clock + callValid + body.length / 50)),
      },
      body,
      signal: call.request.signal,
    }).catch(() => null);
    const reply = await read(response);
    call.sending = false;
    if (reply) return reply;
    // 断在半路，不知道有没有送到。连着就马上问，没连着等重连后问；一直连不上由 goOffline 报错。
    if (live) ask([id]);
    return { pending: true, unknown: true };
  };
  const takeResult = async (id, call) => {
    await call.finished;
    for (;;) {
      call.request = new AbortController();
      const response = await fetch(url(`result/${id}`), { headers: { 'X-Mux-Page': page }, signal: call.request.signal }).catch(() => null);
      if (response?.status === 404) throw unsure();
      const reply = await read(response);
      if (reply) return reply;
      await new Promise(resolve => setTimeout(resolve, 1000));
      if (!live) await new Promise(resolve => waiting.push({ resolve }));
    }
  };
  const send = async (method, args, attempt = 1) => {
    await connected();
    const through = socket;
    const id = randomID();
    const call = { request: new AbortController(), sending: true, accepted: false };
    call.finished = new Promise((resolve, reject) => {
      call.finish = () => { call.accepted = true; resolve(); };
      call.fail = reject;
    });
    call.finished.catch(() => {}); // 直接拿到结果时没有人等它
    calls.set(id, call);
    probe();
    let reply;
    try {
      reply = await post(id, call, method, JSON.stringify(args.map(value => value === undefined ? null : value)));
      if (reply.pending) {
        if (!reply.unknown) call.accepted = true;
        reply = await takeResult(id, call);
      }
    } finally {
      calls.delete(id);
    }
    // 连接一直通着却过期了，是在浏览器里排队太久：同时进行的请求太多。没有执行过，可以重新发。
    if (reply.expired && live && socket === through && attempt < 5) return send(method, args, attempt + 1);
    // Wails 失败时抛出的是字符串，保持一致。
    if (reply.error !== undefined) throw reply.error;
    return reply.result ?? null;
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
  // 用 http://IP 打开时，浏览器不提供剪贴板接口，用老办法复制。
  const copyFallback = text => {
    const focused = document.activeElement;
    const area = element('textarea', { value: text });
    area.style = 'position:fixed;opacity:0';
    // 弹窗打开时，外面的内容不能获得焦点，选不中就复制不了。
    (focused?.closest('dialog, [role="dialog"], [aria-modal="true"]') || document.body).append(area);
    area.select();
    const copied = document.execCommand('copy');
    area.remove();
    focused?.focus({ preventScroll: true });
    return copied;
  };
  if (!navigator.clipboard) {
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async text => {
          if (!copyFallback(text)) throw new Error(t('复制失败，请手动选中复制', 'Copy failed. Select the text and copy it manually'));
        },
        readText: async () => { throw new Error(t('用 http 地址打开时不能读取剪贴板', 'The clipboard can’t be read over http')); },
      },
    });
  }
  const runtime = {
    // 前端有的地方不经过 wailsjs，直接用 window.runtime.EventsOn。
    EventsOn: (name, callback) => runtime.EventsOnMultiple(name, callback, -1),
    EventsOnce: (name, callback) => runtime.EventsOnMultiple(name, callback, 1),
    EventsOnMultiple(name, callback, left) {
      if (name === 'app:request-close') return () => {}; // 桌面窗口点了关闭，确认框只应出现在那个窗口里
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
    ClipboardGetText: () => navigator.clipboard.readText().catch(() => ''),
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
      try { reject(JSON.parse(request.responseText).error); } catch { reject(t(`上传失败：HTTP ${request.status}`, `Upload failed: HTTP ${request.status}`)); }
    };
    request.onerror = () => reject(t('上传中断，请重试', 'Upload interrupted, please try again'));
    request.send(file);
  });

  // frame 搭出对话框的外框，内容由调用者放进 form。
  const frame = (title, onCancel) => {
    const error = element('p', { className: 'bmux-error' });
    const actions = element('div', { className: 'bmux-actions' });
    const form = element('form', { method: 'dialog' }, element('h2', { textContent: title }));
    const box = element('dialog', { className: 'bmux-dialog' }, element('style', { textContent: style }), form);
    box.addEventListener('cancel', event => { event.preventDefault(); onCancel(); });
    return {
      box, form, error,
      button(text, primary, onClick) {
        const node = element('button', { type: 'button', textContent: text, className: primary ? 'bmux-primary' : '', onclick: onClick });
        actions.append(node);
        return node;
      },
      open() {
        form.append(error, actions);
        document.body.append(box);
        box.showModal();
      },
    };
  };

  // 登录失效时就在当前页登录，填了一半的内容还在。
  const askLogin = async response => {
    if (loginBox) return;
    const { box, form, error, button, open } = frame(t('请重新登录', 'Sign in again'), () => {});
    loginBox = box;
    banner.hide();
    const { reason } = await response.json().catch(() => ({}));
    const why = {
      password: t('密码已修改，请用新密码登录。', 'The password was changed. Sign in with the new one.'),
      expired: t('登录已经过期。', 'Your session has expired.'),
      restarted: t('服务重启过。', 'The server was restarted.'),
    }[reason] ?? '';
    const password = element('input', { type: 'password', autocomplete: 'current-password', placeholder: t('密码', 'Password') });
    form.append(element('p', { textContent: `${why}${t('页面上没保存的内容还在。', ' Unsaved changes on this page are kept.')}`.trim() }), password);
    const confirm = button(t('登录', 'Sign in'), true, () => form.onsubmit());
    form.onsubmit = async event => {
      event?.preventDefault();
      confirm.disabled = true;
      error.textContent = '';
      const reply = await fetch(url('login'), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ password: password.value }) })
        .then(result => ({
          401: { error: t('密码不对', 'Wrong password') },
          429: { error: t('输错次数太多，请一分钟后再试', 'Too many attempts. Try again in a minute') },
        }[result.status] ?? result.json()))
        .catch(() => ({ error: t('连接失败，请稍后再试', 'Connection failed, please try again') }));
      confirm.disabled = false;
      if (reply.error !== undefined) {
        error.textContent = reply.error;
        return;
      }
      box.remove();
      loginBox = null;
      if (live) return; // 旧连接还在，过一会儿会自己断开重连
      clearTimeout(offlineTimer);
      offlineTimer = setTimeout(goOffline, firstWait);
      clearTimeout(reconnecting);
      abandon(); // 正在用旧登录连接的话，不等它失败
      connect();
    };
    open();
    password.focus?.();
  };
  // 「系统设置 → 网页管理页」里的退出登录。
  window.muxLogout = async () => {
    await fetch(url('logout'), { method: 'POST' });
    location.replace(url('login'));
  };

  // 服务器上的目录在网页里打不开，显示路径让用户自己去找。
  const showPath = path => {
    const { box, form, error, button, open } = frame(t('这个目录在服务器上', 'This folder is on the server'), () => box.remove());
    form.append(
      element('p', { textContent: t('网页打不开服务器上的目录，可以复制路径，到服务器上打开。', 'A web page can’t open folders on the server. Copy the path and open it there.') }),
      element('input', { type: 'text', readOnly: true, value: path }),
    );
    button(t('关闭', 'Close'), false, () => box.remove());
    const copy = button(t('复制路径', 'Copy path'), true, () => navigator.clipboard.writeText(path).then(
      () => { copy.textContent = t('已复制', 'Copied'); },
      reason => { error.textContent = String(reason.message ?? reason); },
    ));
    open();
  };

  const showDialog = dialog => {
    if (dialogs.has(dialog.id)) return;
    const { box, form, error, button, open } = frame(dialog.title || 'BrowserMux', () => finish(false));
    const finish = (ok, value) => {
      if (!answer(dialog.id, ok, value)) {
        error.textContent = t('连接断开，正在重连，请稍后再试', 'Disconnected. Reconnecting, please try again shortly');
        return;
      }
      box.remove();
    };
    const originalRemove = box.remove.bind(box);
    box.remove = () => { dialogs.delete(dialog.id); originalRemove(); };

    if (dialog.message) form.append(element('p', { textContent: dialog.message }));
    if (dialog.kind === 'open-file') {
      const patterns = (dialog.filters || []).flatMap(filter => filter.pattern.split(';')).map(item => item.trim());
      const accept = patterns.some(item => item === '*' || item === '*.*') ? '' : patterns.map(item => item.replace(/^\*/, '')).join(',');
      const input = element('input', { type: 'file', multiple: Boolean(dialog.multiple), accept });
      const progress = element('progress', { hidden: true, value: 0 });
      form.append(element('p', { textContent: t('文件会上传到服务器后再处理。', 'The file is uploaded to the server first.') }), input, progress);
      button(t('取消', 'Cancel'), false, () => finish(false));
      const confirm = button(t('上传', 'Upload'), true, async () => {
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
      form.append(element('p', { textContent: t('填写服务器上的目录路径。', 'Enter a folder path on the server.') }), input);
      form.onsubmit = event => { event.preventDefault(); confirm(); };
      button(t('取消', 'Cancel'), false, () => finish(false));
      button(t('确定', 'OK'), true, confirm);
    } else {
      const buttons = dialog.buttons?.length ? dialog.buttons : ['确定'];
      // 后端按中文按钮名判断用户点了哪个，所以只翻译显示的文字。
      const labels = { 是: t('是', 'Yes'), 否: t('否', 'No'), 确定: t('确定', 'OK') };
      buttons.forEach((text, index) => button(labels[text] ?? text, index === 0, () => finish(true, text)));
    }
    dialogs.set(dialog.id, box);
    open();
  };

  connect();
})();
