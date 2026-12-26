// 注入脚本的单测，由 bridge_test.go 运行。也可以单独跑：node --test mux/webui/bridge.test.cjs
const test = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, 'assets/bridge.js'), 'utf8');
const flush = async () => { for (let i = 0; i < 20; i++) await null; };

// 只有注入脚本用到的那点 DOM。
class Node {
  constructor(tag) { this.tag = tag; this.children = []; this.style = {}; this.listeners = {}; this.dataset = {}; }
  append(...items) { for (const item of items) { if (item instanceof Node) item.parent = this; this.children.push(item); } }
  remove() { if (this.parent) this.parent.children = this.parent.children.filter(item => item !== this); this.parent = null; }
  setAttribute(name, value) { this[name] = value; }
  addEventListener(name, listener) { (this.listeners[name] ??= []).push(listener); }
  select() { this.selected = true; }
  click() { this.onclick?.({ preventDefault() {} }); }
  showModal() { this.open = true; }
  get text() { return [this.textContent ?? '', ...this.children.map(item => typeof item === 'string' ? item : item.text)].join(''); }
  find(match) {
    for (const item of this.children) {
      if (!(item instanceof Node)) continue;
      if (match(item)) return item;
      const found = item.find(match);
      if (found) return found;
    }
    return null;
  }
}

// open 打开一个页面。fetch 默认立即成功，返回调用的函数名；测试可以换掉 page.answer。
function open(t, { language, methods = ['Save', 'Load'], ...globals } = {}) {
  t.mock.timers.enable({ apis: ['setTimeout', 'setInterval', 'Date'], now: 1_000_000 });
  const page = {
    silent: false, sockets: [], requests: [], reloads: 0, went: '', on: {}, copied: [],
    answer: request => ({ status: 200, body: { result: request.method } }),
    get socket() { return page.sockets.at(-1); },
    get calls() { return page.requests.filter(request => request.method); },
    get banner() { return document.body.find(node => node.className === 'bmux-banner')?.text ?? ''; },
  };
  class FakeSocket {
    static OPEN = 1;
    constructor(url) { this.url = url; this.readyState = 0; this.sent = []; page.sockets.push(this); }
    send(data) {
      const message = JSON.parse(data);
      this.sent.push(message);
      if (message.type === 'ping' && !page.silent) Promise.resolve().then(() => this.receive({ type: 'pong', now: Date.now() }));
    }
    close() { this.readyState = 3; this.closed = true; }
    // 下面几个由测试调用，代表服务器和网络的动作。
    receive(message) { this.onmessage?.({ data: JSON.stringify(message) }); }
    accept(now = Date.now()) { this.readyState = 1; this.onopen?.(); this.receive({ type: 'subscribed', seq: 0, now }); }
    drop() { this.readyState = 3; this.onclose?.(); }
  }
  const document = { body: new Node('body'), createElement: tag => new Node(tag), execCommand: () => { if (page.copyFails) return false; page.copied.push(document.body.children.at(-1).value); return true; } };
  const storage = { app_settings: language && JSON.stringify({ language }) };
  const window = {
    crypto: globalThis.crypto, WebSocket: FakeSocket, document, console, AbortController, AbortSignal, URL,
    location: { protocol: 'http:', host: 'server', reload: () => { page.reloads++; }, replace: to => { page.went = to; } },
    sessionStorage: { getItem: () => null, setItem() {} },
    localStorage: { getItem: key => storage[key] ?? null, setItem: (key, value) => { storage[key] = value; } },
    Date: globalThis.Date, navigator: {}, innerWidth: 1440, innerHeight: 900, addEventListener: (name, listener) => { (page.on[name] ??= []).push(listener); },
    setTimeout: (...args) => setTimeout(...args), clearTimeout: id => clearTimeout(id), setInterval: (...args) => setInterval(...args),
    fetch: (url, options = {}) => new Promise((resolve, reject) => {
      const request = { url, method: url.split('/rpc/')[1], headers: options.headers ?? {}, options };
      page.requests.push(request);
      options.signal?.addEventListener('abort', () => reject(new Error('aborted')));
      const reply = page.answer(request);
      if (reply === null) return; // 没有回音
      if (reply instanceof Error) return reject(reply);
      resolve({ status: reply.status, ok: reply.status < 400, json: async () => reply.body });
    }),
    ...globals,
  };
  window.window = window;
  vm.runInNewContext(source.replace('__BOOT__', JSON.stringify({ methods, prefix: '/__mux/', environment: { platform: 'linux' } })), window);
  page.window = window;
  page.app = window.go.main.App;
  // 小步前进：定时器里再设的定时器，一次跳太远会算错时间。
  page.tick = async ms => { for (let done = 0; done < ms; done += 100) { t.mock.timers.tick(100); await flush(); } };
  return page;
}

// settled 记下一次调用的结果，还没有结果时是 undefined。
function settled(promise) {
  const state = {};
  promise.then(value => { state.value = value; }, error => { state.error = String(error); });
  return state;
}

test('断开超过 2 秒后提示，期间点的操作报错，恢复后不会自己执行', async t => {
  const page = open(t);
  page.socket.accept();
  assert.strictEqual(await page.app.Load(), 'Load');

  page.socket.drop();
  await flush();
  const clicks = [1, 2, 3].map(() => settled(page.app.Save()));
  await page.tick(2000);
  assert.match(page.banner, /连接断开了/);
  for (const click of clicks) assert.match(click.error, /没有执行/);
  const later = settled(page.app.Save());
  await flush();
  assert.match(later.error, /没有执行/, '已经提示断开后，点了应当马上报错');

  await page.tick(3000);
  page.socket.accept();
  await page.tick(10000);
  assert.strictEqual(page.banner, '');
  assert.strictEqual(page.calls.filter(call => call.method === 'Save').length, 0);
  assert.strictEqual(await page.app.Save(), 'Save');
});

test('一闪而过的断开不提示，也不影响操作', async t => {
  const page = open(t);
  page.socket.accept();
  page.socket.drop();
  await flush();
  const call = settled(page.app.Load());
  await page.tick(500);
  page.socket.accept();
  await flush();
  assert.strictEqual(call.value, 'Load');
  await page.tick(5000);
  assert.strictEqual(page.banner, '');
});

test('一直连不上时提示检查反向代理，连上后重新加载', async t => {
  const page = open(t);
  const loading = settled(page.app.Load());
  page.socket.drop();
  await page.tick(5000);
  assert.match(page.banner, /反向代理.*WebSocket.*Host/);
  assert.ok(loading.error);
  assert.strictEqual(page.reloads, 0);
  await page.tick(10000);
  page.socket.accept();
  assert.strictEqual(page.reloads, 1, '刚才的内容都没加载出来，要重新加载');
});

test('网络很慢、每次都连得很晚时，不会反复重新加载', async t => {
  const sessionStorage = { items: {}, getItem(key) { return this.items[key] ?? null; }, setItem(key, value) { this.items[key] = String(value); } };
  for (const reloads of [1, 0]) {
    t.mock.timers.reset();
    const page = open(t, { sessionStorage });
    await page.tick(6000);
    page.socket.accept();
    assert.strictEqual(page.reloads, reloads);
    if (!reloads) assert.strictEqual(await page.app.Load(), 'Load', '不重新加载时照常可用');
  }
});

test('看起来连着、其实不通时，5 秒内报错并重新连接', async t => {
  const page = open(t);
  page.socket.accept();
  page.answer = () => null; // 请求发出去就没有回音
  page.silent = true;
  const dead = page.socket;
  const click = settled(page.app.Save());
  await flush();
  assert.ok(dead.sent.some(message => message.type === 'ping'));
  await page.tick(5000);
  assert.match(click.error, /不确定/, '请求可能已经送到，不能说没有执行');
  assert.match(page.banner, /连接断开了/);
  assert.ok(dead.closed);
  assert.notStrictEqual(page.socket, dead, '应当换一个新连接');
  dead.receive({ type: 'event', seq: 9, name: 'x', data: [] }); // 旧连接上迟到的消息不能再处理
});

test('有回音时不会误判成断开', async t => {
  const page = open(t);
  page.socket.accept();
  page.answer = () => null;
  const slow = settled(page.app.Save());
  for (let i = 0; i < 6; i++) await page.tick(4000);
  assert.deepStrictEqual(slow, {});
  assert.strictEqual(page.banner, '');
  assert.ok(page.socket.sent.filter(message => message.type === 'ping').length > 1, '没有操作时也要定时确认');
});

test('每次调用都带上有效期，用服务器的时间', async t => {
  const page = open(t);
  page.socket.accept(Date.now() + 60_000); // 服务器的钟快一分钟
  await page.app.Save();
  const expires = Number(page.calls[0].headers['X-Mux-Expires']) - 60_000 - Date.now();
  assert.ok(expires > 1000 && expires < 4000, `有效期 ${expires} 毫秒，要比判断断开的时间短`);
});

test('排队太久过期、但连接一直是通的，重新发一次', async t => {
  const page = open(t);
  page.socket.accept();
  let late = true;
  page.answer = request => {
    if (!late) return { status: 200, body: { result: request.method } };
    late = false;
    return { status: 409, body: { error: '太晚了', expired: true } };
  };
  assert.strictEqual(await page.app.Save(), 'Save');
  page.answer = () => ({ status: 409, body: { error: '太晚了', expired: true } });
  await assert.rejects(page.app.Save(), error => /太晚了/.test(String(error)), '不能一直重发');
});

test('断开期间后台刷新失败，不逐条记进通知中心', async t => {
  const page = open(t);
  page.socket.accept();
  page.socket.drop();
  await page.tick(2000);
  const reported = reason => {
    let stopped = false;
    for (const listener of page.on.unhandledrejection) listener({ reason, preventDefault() {}, stopImmediatePropagation() { stopped = true; } });
    return !stopped;
  };
  const error = await page.app.Load().catch(reason => reason);
  assert.strictEqual(reported(error), false);
  assert.strictEqual(reported('别的错误'), true);
});

// longCalls 让每次调用都先回复“还在执行”，结果放在 results 里等着取。
function longCalls(page, results = {}) {
  page.answer = request => {
    if (request.method) return { status: 202, body: { pending: true } };
    const id = request.url.split('/result/')[1];
    return id in results ? { status: 200, body: results[id] } : { status: 404, body: { error: '没有' } };
  };
  return results;
}
const idOf = call => call.headers['X-Mux-Call'];

test('执行得久的调用，等服务器通知后再取结果', async t => {
  const page = open(t);
  page.socket.accept();
  const results = longCalls(page);
  const call = settled(page.app.Save());
  const failing = settled(page.app.Load());
  await page.tick(60_000);
  assert.deepStrictEqual([call, failing], [{}, {}], '还没有结果，不能超时');
  const [save, load] = page.calls;
  assert.notStrictEqual(idOf(save), idOf(load));
  results[idOf(save)] = { result: '好了' };
  results[idOf(load)] = { error: '后端说的原因' };
  page.socket.receive({ type: 'done', id: idOf(save) });
  page.socket.receive({ type: 'done', id: idOf(load) });
  await flush();
  assert.strictEqual(call.value, '好了');
  assert.strictEqual(failing.error, '后端说的原因');
});

test('正在执行的调用不受断线影响，重连后问服务器结果', async t => {
  const page = open(t);
  page.socket.accept();
  const results = longCalls(page);
  const call = settled(page.app.Save());
  await flush();
  const id = idOf(page.calls[0]);
  page.socket.drop();
  await page.tick(30_000);
  assert.deepStrictEqual(call, {}, '后端还在执行，不能报错');
  results[id] = { result: '好了' };
  page.socket.accept();
  assert.deepStrictEqual(page.socket.sent.find(message => message.type === 'calls')?.ids, [id]);
  page.socket.receive({ type: 'done', id });
  await flush();
  assert.strictEqual(call.value, '好了');
});

test('请求断在半路，很快重连上时问清楚有没有执行', async t => {
  const page = open(t);
  page.socket.accept();
  page.answer = () => new Error('reset');
  const [ran, lost] = [settled(page.app.Save()), settled(page.app.Load())];
  await flush();
  page.socket.drop();
  await page.tick(500);
  const [save, load] = page.calls.map(idOf);
  longCalls(page, { [save]: { result: '其实执行了' } });
  page.socket.accept();
  assert.deepStrictEqual(page.socket.sent.find(message => message.type === 'calls')?.ids, [save, load]);
  page.socket.receive({ type: 'done', id: save });
  page.socket.receive({ type: 'lost', id: load });
  await flush();
  assert.strictEqual(ran.value, '其实执行了');
  assert.match(lost.error, /不确定/);
});

test('回复收到一半断开，当作断在半路', async t => {
  const page = open(t);
  page.socket.accept();
  page.answer = () => ({ status: 200, body: Promise.reject(new Error('cut')) });
  const call = settled(page.app.Save());
  await flush();
  assert.deepStrictEqual(call, {});
  assert.deepStrictEqual(page.socket.sent.at(-1), { type: 'calls', ids: [idOf(page.calls[0])] });
});

test('取结果时又断开，重连后接着取', async t => {
  const page = open(t);
  page.socket.accept();
  const results = longCalls(page);
  const call = settled(page.app.Save());
  await flush();
  const id = idOf(page.calls[0]);
  const { answer } = page;
  page.answer = () => new Error('reset');
  page.socket.receive({ type: 'done', id });
  await flush();
  page.socket.drop();
  await page.tick(5000);
  page.answer = answer;
  results[id] = { result: '好了' };
  page.socket.accept();
  await page.tick(2000);
  assert.strictEqual(call.value, '好了');
});

test('服务重启后，之前的调用不再一直等', async t => {
  const page = open(t);
  page.socket.accept();
  longCalls(page);
  const call = settled(page.app.Save());
  await flush();
  page.socket.drop();
  await page.tick(5000);
  page.socket.accept();
  page.socket.receive({ type: 'lost', id: idOf(page.calls[0]) });
  await flush();
  assert.match(call.error, /不确定/);
});

test('页面直接用 window.runtime.EventsOn 也能收到事件', async t => {
  const page = open(t);
  page.socket.accept();
  const got = [];
  const off = page.window.runtime.EventsOn('crashed', value => got.push(value));
  page.window.runtime.EventsOnce('ready', value => got.push(value));
  assert.deepStrictEqual(page.socket.sent.at(-1).names, ['crashed', 'ready']);
  page.socket.receive({ type: 'event', seq: 1, name: 'crashed', data: ['甲'] });
  page.socket.receive({ type: 'event', seq: 2, name: 'ready', data: ['一'] });
  page.socket.receive({ type: 'event', seq: 3, name: 'ready', data: ['二'] });
  off();
  page.socket.receive({ type: 'event', seq: 4, name: 'crashed', data: ['乙'] });
  assert.deepStrictEqual(got, ['甲', '一']);
});

test('桌面窗口点了关闭，不在网页上弹确认框', async t => {
  const page = open(t);
  page.socket.accept();
  page.window.runtime.EventsOn('app:request-close', () => assert.fail('网页不应处理'));
  page.socket.receive({ type: 'event', seq: 1, name: 'app:request-close', data: [] });
  assert.ok(!page.socket.sent.at(-1).names.includes('app:request-close'));
});

test('补收没看过的通知，不重复，也知道是什么时候发生的', async t => {
  const page = open(t);
  const got = [];
  const listen = target => target.window.runtime.EventsOnMultiple('crashed', text => got.push([text, target.window.muxReplayedAt ?? null]), -1);
  listen(page);
  page.socket.accept();
  assert.strictEqual(page.socket.sent.at(-1).seen, 0);
  const now = Date.now();
  page.socket.receive({ type: 'event', seq: 7, notice: 500, ago: 3_600_000, name: 'crashed', data: ['一小时前'] });
  page.socket.receive({ type: 'event', seq: 7, notice: 500, ago: 3_600_000, name: 'crashed', data: ['一小时前'] });
  page.socket.receive({ type: 'event', seq: 8, notice: 600, ago: 5, name: 'crashed', data: ['刚刚'] });
  assert.deepStrictEqual(got, [['一小时前', now - 3_600_000], ['刚刚', null]]);
  assert.strictEqual(page.window.muxReplayedAt, undefined, '处理完要清掉，不能影响后面的通知');

  t.mock.timers.reset();
  const next = open(t, { localStorage: page.window.localStorage });
  listen(next);
  next.socket.accept();
  assert.strictEqual(next.socket.sent.at(-1).seen, 600, '刷新后从看过的地方接着收');
});

// loggedOut 让服务器拒绝所有请求，直到用 password 登录。
function loggedOut(page, reason, password = 'right') {
  const { answer } = page;
  page.answer = request => {
    if (!request.url.endsWith('/login')) return { status: 401, body: { error: '请先登录', reason } };
    if (JSON.parse(request.options.body).password !== password) return { status: 401, body: { error: '密码不对' } };
    page.answer = answer;
    return { status: 200, body: { result: true } };
  };
}
const loginBox = page => page.window.document.body.find(node => node.tag === 'dialog');

test('登录失效时在当前页登录，不跳走', async t => {
  const page = open(t);
  page.socket.accept();
  loggedOut(page, 'restarted');
  const call = settled(page.app.Save());
  await flush();
  assert.match(call.error, /登录/);
  page.socket.drop();
  await page.tick(5000);
  const box = loginBox(page);
  assert.match(box.text, /服务重启过/);
  assert.strictEqual(page.window.document.body.children.length, 1, '只弹一个，也不再提示连接断开');
  const submit = async password => {
    box.find(node => node.type === 'password').value = password;
    box.find(node => node.tag === 'form').onsubmit({ preventDefault() {} });
    await flush();
  };
  await submit('wrong');
  assert.match(box.text, /密码不对/);
  const before = page.sockets.length;
  await submit('right');
  assert.strictEqual(page.sockets.length, before + 1, '登录后马上重连');
  page.socket.accept();
  assert.strictEqual(loginBox(page), null);
  assert.strictEqual(page.went, '');
  assert.strictEqual(await page.app.Save(), 'Save');
});

test('重启的那一刻点的操作，登录后不会自己执行', async t => {
  const page = open(t);
  page.socket.accept();
  loggedOut(page, 'restarted');
  page.socket.drop();
  const click = settled(page.app.Save()); // 还没提示断开，先等着
  await page.tick(3000);
  assert.ok(loginBox(page));
  assert.match(click.error, /没有执行/);
  const box = loginBox(page);
  box.find(node => node.type === 'password').value = 'right';
  box.find(node => node.tag === 'form').onsubmit();
  await flush();
  page.socket.accept();
  await page.tick(1000);
  assert.strictEqual(page.calls.length, 0);
});

test('在别的窗口登录了，这里的登录框自己关掉', async t => {
  const page = open(t);
  page.socket.accept();
  const { answer } = page;
  loggedOut(page, 'password');
  page.socket.drop();
  await page.tick(1000);
  assert.match(loginBox(page).text, /密码已修改/);
  page.answer = answer;
  await page.tick(11_000);
  page.socket.accept();
  assert.strictEqual(loginBox(page), null);
});

test('退出登录', async t => {
  const page = open(t);
  page.socket.accept();
  await page.window.muxLogout();
  assert.ok(page.requests.some(request => request.url === '/__mux/logout' && request.options.method === 'POST'));
  assert.strictEqual(page.went, '/__mux/login');
});

test('用 http://IP 打开时没有剪贴板接口，补一个能用的', async t => {
  const page = open(t);
  await page.window.navigator.clipboard.writeText('快捷码');
  assert.deepStrictEqual(page.copied, ['快捷码']);
  assert.strictEqual(page.window.document.body.children.length, 0, '用完要清理');
  page.copyFails = true;
  await assert.rejects(page.window.navigator.clipboard.writeText('x'), '复制失败时不能当作成功');
  assert.strictEqual(await page.window.runtime.ClipboardSetText('x'), false);
});

test('浏览器自带剪贴板接口时不替换', async t => {
  const own = { writeText: async () => {} };
  assert.strictEqual(open(t, { navigator: { clipboard: own } }).window.navigator.clipboard, own);
});

test('弹窗打开时，在弹窗里面复制', async t => {
  // 弹窗外面的内容不能获得焦点，选不中就复制不了。
  const page = open(t);
  const modal = new Node('dialog');
  page.window.document.activeElement = { closest: selector => /dialog/.test(selector) ? modal : null, focus() { page.refocused = true; } };
  let inside = false;
  page.window.document.execCommand = () => { inside = modal.children.length === 1; return true; };
  await page.window.navigator.clipboard.writeText('x');
  assert.ok(inside);
  assert.ok(page.refocused, '复制后焦点要回到原来的地方');
});

test('打开服务器上的目录时，显示路径并可以复制', async t => {
  const page = open(t);
  page.socket.accept();
  page.socket.receive({ type: 'path', path: '/srv/data/extensions' });
  const box = page.window.document.body.find(node => node.tag === 'dialog');
  assert.ok(box?.open);
  assert.strictEqual(box.find(node => node.tag === 'input').value, '/srv/data/extensions');
  page.window.document.activeElement = { closest: () => box, focus() {} };
  page.window.document.execCommand = () => { page.copied.push(box.children.at(-1).value); return true; };
  box.find(node => node.textContent === '复制路径').click();
  await flush();
  assert.deepStrictEqual(page.copied, ['/srv/data/extensions']);
  box.find(node => node.textContent === '关闭').click();
  assert.strictEqual(page.window.document.body.children.length, 0);
});

test('英文界面里，对话框自己的文字没有中文', async t => {
  const page = open(t, { language: 'en-US' });
  page.socket.accept();
  for (const message of [
    { type: 'path', path: '/srv' },
    ...['open-file', 'open-dir', 'message'].map(kind => ({ type: 'dialog', dialog: { id: kind, kind, title: 'Title', filters: [] } })),
  ]) {
    page.socket.receive(message);
    const box = page.window.document.body.children.at(-1);
    assert.doesNotMatch(box.text, /[\u4e00-\u9fff]/, JSON.stringify(message));
  }
});

test('提示跟随界面语言', async t => {
  const page = open(t, { language: 'en-US' });
  page.socket.accept();
  page.socket.drop();
  await page.tick(2000);
  assert.match(page.banner, /Reconnecting/);
  assert.doesNotMatch(page.banner, /[\u4e00-\u9fff]/);
});
