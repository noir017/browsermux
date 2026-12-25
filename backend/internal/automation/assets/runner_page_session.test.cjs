// 页面会话的单测：node --test backend/internal/automation/assets/runner_page_session.test.cjs
// 会话占用标准输入输出，所以在子进程里跑；浏览器用最小的假对象代替。
const { EventEmitter } = require('node:events');

class FakePage extends EventEmitter {
  constructor(context, { id, title }) {
    super();
    Object.assign(this, { context, id, name: title, closed: false });
  }
  url() { return `https://site.test/${this.name}`; }
  async title() { return this.name; }
  isClosed() { return this.closed; }
  async close() { this.closed = true; }
  async bringToFront() { this.context.fronted.push(this.name); }
  async screenshot() {}
  mainFrame() { return this; }
  async goto(url) { this.name = url; return null; }
  async evaluateHandle() { return { evaluate: async () => 0, dispose: async () => {} }; }
  async evaluate(expression) {
    if (expression === 'hang') return new Promise(() => {});
    if (expression === 'fronted') return this.context.fronted.join();
    return true;
  }
  locator(selector) {
    const locator = {
      first: () => locator,
      click: async ({ timeout }) => {
        if (selector === '#missing') throw new Error(`limit ${Math.round(timeout / 100) * 100}`);
      },
      fill: async (_, { timeout }) => {
        await new Promise((resolve) => setTimeout(resolve, 300));
        if (selector === '#last') throw new Error(`limit ${Math.round(timeout / 100) * 100}`);
      },
    };
    return locator;
  }
}

if (process.argv[2] === 'child') {
  const { runPageSession } = require('./runner_page_session.cjs');
  const payload = JSON.parse(process.argv[3]);
  let created = 0;
  const context = new EventEmitter();
  const pages = payload.pages.map((page) => new FakePage(context, page));
  context.pages = () => pages.filter((page) => !page.closed);
  context.fronted = []; // 被切到前台的标签页
  context.newPage = async () => {
    created += 1;
    const page = new FakePage(context, { id: `new-${created}`, title: 'blank' });
    pages.push(page);
    context.emit('page', page);
    return page;
  };
  context.newCDPSession = async (page) => ({
    send: async () => ({ targetInfo: { targetId: page.id } }),
    detach: async () => {},
  });
  const browser = Object.assign(new EventEmitter(), { contexts: () => [context], close: async () => {} });
  runPageSession(payload, { connectOverCDP: async () => browser });
} else {
  const test = require('node:test');
  const assert = require('node:assert');
  const http = require('node:http');
  const readline = require('node:readline');
  const { spawn } = require('node:child_process');

  // 启动一个会话，返回 send(指令) → 响应。
  const openSession = async (t, options = {}) => {
    const server = http.createServer((_, res) => res.end(JSON.stringify({ ok: true, debugPort: 1 })));
    await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
    const payload = {
      launchBaseUrl: `http://127.0.0.1:${server.address().port}`,
      pages: [{ id: 'T1', title: 'one' }],
      ...options,
    };
    const child = spawn(process.execPath, [__filename, 'child', JSON.stringify(payload)], {
      stdio: ['pipe', 'pipe', 'inherit'],
    });
    t.after(() => {
      child.kill();
      server.close();
    });
    const lines = readline.createInterface({ input: child.stdout })[Symbol.asyncIterator]();
    const next = async () => JSON.parse((await lines.next()).value);
    assert.equal((await next()).type, 'ready');
    let id = 0;
    return async (action, args = {}, extra = {}) => {
      id += 1;
      child.stdin.write(`${JSON.stringify({ id, action, args, ...extra })}\n`);
      const reply = await next();
      assert.equal(reply.id, id);
      return reply;
    };
  };

  test('超时按每条指令自己的算，不带时是 30 秒', { timeout: 8000 }, async (t) => {
    const send = await openSession(t);
    const missing = { selector: '#missing' };
    assert.equal((await send('click', missing, { timeoutMs: 2000 })).error, 'limit 2000');
    assert.equal((await send('click', missing)).error, 'limit 30000');
    assert.equal((await send('click', missing, { timeoutMs: 9000 })).error, 'limit 9000');
  });

  test('一次填多个字段共用一份超时', { timeout: 8000 }, async (t) => {
    const send = await openSession(t);
    const fields = ['#a', '#b', '#last'].map((selector) => ({ selector, value: 'x' }));
    const { error } = await send('fill', { fields }, { timeoutMs: 2000 });
    const left = Number(error.replace('limit ', '')); // 前两个字段各用掉 300 毫秒
    assert.ok(left > 0 && left <= 1400, error);
  });

  test('脚本超时只让这一次失败，会话还能用', { timeout: 8000 }, async (t) => {
    const send = await openSession(t);
    const reply = await send('evaluate', { expression: 'hang' }, { timeoutMs: 100 });
    assert.match(reply.error, /evaluate: Timeout \d+ms exceeded.*may still be running/);
    assert.equal((await send('evaluate', { expression: '1' })).result.value, true);
  });

  // 多个客户端：指令带上 client，返回当前标签页的标题。
  const titleOf = async (send, client) => (await send('click', { selector: '#ok' }, { client })).result.title;
  const openTab = (send, client, url) => send('tabs', { op: 'new', url }, { client });

  test('每个客户端有自己的当前标签页，新来的接着用最近用过的', { timeout: 8000 }, async (t) => {
    const send = await openSession(t);
    assert.equal(await titleOf(send, 'A'), 'one');
    assert.equal((await openTab(send, 'B', 'b-page')).tab, 'new-1');
    assert.equal(await titleOf(send, 'A'), 'one');
    assert.equal(await titleOf(send, 'B'), 'b-page');
    const active = (await send('tabs', {}, { client: 'A' })).result.items.filter((item) => item.active);
    assert.deepEqual(active.map((item) => item.title), ['one']);

    await titleOf(send, 'B');
    assert.equal(await titleOf(send, 'C'), 'b-page');
  });

  test('截图前把后台标签页切到前台，已经在前台的不动', { timeout: 8000 }, async (t) => {
    const send = await openSession(t, { artifactDir: require('node:os').tmpdir() });
    const fronted = async () => (await send('evaluate', { expression: 'fronted' })).result.value;
    await send('screenshot', {}, { client: 'A' });
    assert.equal(await fronted(), '');
    await openTab(send, 'B', 'b-page');
    await send('screenshot', {}, { client: 'B' });
    assert.equal(await fronted(), '');
    await send('screenshot', {}, { client: 'A' });
    await send('screenshot', {}, { client: 'A' });
    assert.equal(await fronted(), 'one');
  });

  test('没有标识的调用共用一个当前标签页，和以前一样', { timeout: 8000 }, async (t) => {
    const send = await openSession(t);
    await send('tabs', { op: 'new', url: 'two' });
    assert.equal(await titleOf(send), 'two');
    await send('tabs', { op: 'close', index: 1 });
    assert.equal(await titleOf(send), 'one');
  });

  test('关掉自己的标签页后，不会落到别的客户端的标签页上', { timeout: 8000 }, async (t) => {
    const send = await openSession(t);
    assert.equal(await titleOf(send, 'A'), 'one');
    await openTab(send, 'B', 'b-page');
    await send('tabs', { op: 'close', index: 1 }, { client: 'B' });
    assert.equal(await titleOf(send, 'B'), 'blank');
    assert.equal(await titleOf(send, 'A'), 'one');
  });

  test('重新连上来的客户端关掉新标签页后，回到原来的标签页', { timeout: 8000 }, async (t) => {
    const send = await openSession(t);
    assert.equal(await titleOf(send, '断开前'), 'one');
    assert.equal(await titleOf(send, '重连后'), 'one');
    await openTab(send, '重连后', 'two');
    await send('tabs', { op: 'close', index: 1 }, { client: '重连后' });
    assert.equal(await titleOf(send, '重连后'), 'one');
  });

  test('会话重建后每个客户端回到自己的标签页', { timeout: 8000 }, async (t) => {
    // 重连后浏览器把最近激活的排在最前面，和原来的顺序不同。
    const pages = [{ id: 'T2', title: 'two' }, { id: 'T1', title: 'one' }, { id: 'T3', title: 'three' }];
    const send = await openSession(t, { pages, clientTabs: { A: 'T1', B: 'T2', C: '已经关掉的' } });
    assert.equal(await titleOf(send, 'A'), 'one');
    assert.equal(await titleOf(send, 'B'), 'two');
    assert.equal(await titleOf(send, 'C'), 'three');
  });

  test('标签页按标识操作，关闭和切换后说明是哪一个', { timeout: 8000 }, async (t) => {
    const pages = ['ONE', 'TWO', 'THREE'].map((title, i) => ({ id: `T${i + 1}`, title }));
    const send = await openSession(t, { pages });
    assert.deepEqual((await send('tabs')).result.items.map((item) => item.id), ['T1', 'T2', 'T3']);

    const selected = (await send('tabs', { op: 'select', id: 'T2' })).result;
    assert.deepEqual([selected.tab.id, selected.tab.title, selected.title], ['T2', 'TWO', 'TWO']);
    const closed = (await send('tabs', { op: 'close', id: 'T1' })).result;
    assert.deepEqual([closed.tab.id, closed.tab.title, closed.count], ['T1', 'ONE', 2]);
    assert.match((await send('tabs', { op: 'close', id: 'T1' })).error, /tab not found: T1/);
  });

  test('编号只对应自己列出来的那一份，没列过就不猜', { timeout: 8000 }, async (t) => {
    const pages = ['ONE', 'TWO', 'THREE'].map((title, i) => ({ id: `T${i + 1}`, title }));
    const send = await openSession(t, { pages, rebuilt: true });
    // 会话是重建的，编号可能是上一个会话的，顺序已经变了。
    assert.match((await send('tabs', { op: 'close', index: 0 }, { client: 'A' })).error, /list the tabs first/);

    await send('tabs', {}, { client: 'A' });
    await send('tabs', { op: 'close', id: 'T1' }, { client: 'B' });
    // A 看到的 1 号是 TWO，不会因为别人关了 0 号就变成 THREE。
    assert.equal((await send('tabs', { op: 'select', index: 1 }, { client: 'A' })).result.title, 'TWO');
    assert.match((await send('tabs', { op: 'close', index: 0 }, { client: 'A' })).error, /already closed/);
    // 自己关掉的照旧往前补位，和以前一样。
    await send('tabs', {}, { client: 'A' });
    await send('tabs', { op: 'close', index: 0 }, { client: 'A' });
    assert.equal((await send('tabs', { op: 'close', index: 0 }, { client: 'A' })).result.tab.title, 'THREE');
  });

  test('第一次建立的会话，没列过也可以直接用编号', { timeout: 8000 }, async (t) => {
    const pages = ['ONE', 'TWO'].map((title, i) => ({ id: `T${i + 1}`, title }));
    const send = await openSession(t, { pages });
    assert.equal((await send('tabs', { op: 'select', index: 1 })).result.title, 'TWO');
  });

  test('每次调用都重新连接的客户端，可以用上一次连接列出的编号', { timeout: 8000 }, async (t) => {
    const pages = ['ONE', 'TWO'].map((title, i) => ({ id: `T${i + 1}`, title }));
    const send = await openSession(t, { pages });
    await send('tabs', {}, { client: '第一次' });
    assert.equal((await send('tabs', { op: 'close', index: 0 }, { client: '第二次' })).result.tab.title, 'ONE');
  });

  test('元素编号在会话重建后接着往下排，旧编号不会指到别的元素', { timeout: 8000 }, async (t) => {
    const first = await openSession(t);
    assert.equal((await first('click', { selector: '#ok' })).nextRef, 1);
    const second = await openSession(t, { firstRef: 8 });
    assert.equal((await second('click', { selector: '#ok' })).nextRef, 8);
    assert.match((await second('click', { selector: 'e3' })).error, /ref not found: e3/);
  });
}
