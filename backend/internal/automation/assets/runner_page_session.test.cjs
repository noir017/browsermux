// 页面会话的单测：node --test backend/internal/automation/assets/runner_page_session.test.cjs
// 会话占用标准输入输出，所以在子进程里跑；浏览器用最小的假对象代替。
const { EventEmitter } = require('node:events');

class FakePage extends EventEmitter {
  constructor(context, { id, title }) {
    super();
    Object.assign(this, { context, id, name: title, closed: false, clicks: 0 });
  }
  url() { return `https://site.test/${this.name}`; }
  async title() { return this.name; }
  isClosed() { return this.closed; }
  async close() { this.closed = true; }
  async bringToFront() {}
  mainFrame() { return this; }
  async goto(url) { this.name = url; return null; }
  async evaluateHandle() { return { evaluate: async () => 0, dispose: async () => {} }; }
  async evaluate(expression) {
    if (expression === 'hang') return new Promise(() => {});
    if (expression === 'clicks') return this.clicks;
    return true;
  }
  locator(selector) {
    const locator = {
      first: () => locator,
      click: async ({ timeout }) => {
        if (selector === '#missing') throw new Error(`limit ${Math.round(timeout / 100) * 100}`);
        this.clicks += 1;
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
  context.newPage = async () => {
    created += 1;
    pages.push(new FakePage(context, { id: `new-${created}`, title: 'blank' }));
    return pages[pages.length - 1];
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
}
