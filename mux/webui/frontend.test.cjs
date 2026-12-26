// 前端里和网页版有关的几个小模块。由 bridge_test.go 运行。
const test = require('node:test');
const assert = require('node:assert');

const skip = process.features.typescript ? false : '这个版本的 Node 不能直接读 TypeScript';

test('后端的错误文字能从 message 里读到，当字符串用也还是原文', { skip }, async () => {
  const reason = 'exec: "xdg-open": executable file not found';
  const logged = [];
  globalThis.window = { go: { main: { App: {
    Open: async () => { throw reason; },
    Broken: async () => { throw new TypeError('坏了'); },
    Works: async () => 1,
    FrontendOperationLog: async (...args) => { logged.push(args); throw '记不下来'; },
  } } } };
  require('../../frontend/src/utils/wailsOperationLogger.ts').installWailsOperationLogger();
  const { Open, Broken, Works } = window.go.main.App;

  const error = await Open().catch(caught => caught);
  // 页面里的几种写法都要显示原因。
  assert.strictEqual(error?.message || '打开目录失败', reason);
  assert.strictEqual(typeof error === 'string' ? error : error?.message || '打开目录失败', reason);
  assert.strictEqual(String(error), reason);
  assert.strictEqual(`${error}`, reason);
  assert.ok(error instanceof Error);

  assert.ok(await Broken().catch(caught => caught) instanceof TypeError, '本来就是 Error 的不动');
  assert.strictEqual(await Works(), 1);
  assert.deepStrictEqual(logged.filter(entry => !entry[2]).map(entry => entry[4]), [reason, '坏了']);
});

test('窄屏和宽屏的布局分开记，默认值也不同', { skip }, () => {
  const storage = new Map([['view', 'table']]); // 以前没分开记，手机上只要打开过就是 table
  globalThis.localStorage = { getItem: key => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value) };
  const { loadLayout, saveLayout } = require('../../frontend/src/mux/smallScreen.ts');
  globalThis.window = { innerWidth: 390 };
  assert.strictEqual(loadLayout('view', 'table', 'card'), 'card');
  saveLayout('view', 'list');
  assert.strictEqual(loadLayout('view', 'table', 'card'), 'list', '用户改过就记住');
  window.innerWidth = 1440;
  assert.strictEqual(loadLayout('view', 'card', 'card'), 'table', '电脑上不受手机上的选择影响');
});
