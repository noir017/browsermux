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

test('保存实例前能认出别处改了哪几项', { skip }, () => {
  const { changedFields } = require('../../frontend/src/mux/profileConflict/changes.ts');
  const before = { profileName: '甲', tags: ['a'], proxyMode: 'fixed', proxyId: 'p1', updatedAt: '1', running: false };
  assert.deepStrictEqual(changedFields(before, { ...before, updatedAt: '2', running: true, lastStartAt: 'x' }), [], '启动、停止不算改过');
  assert.deepStrictEqual(changedFields({ ...before, coreId: '' }, { ...before, coreId: 'default' }), [], '启动时会把空的内核写成 default，都表示用默认内核');
  assert.deepStrictEqual(changedFields(before, { ...before, tags: ['a', 'b'], proxyId: 'p2' }), ['代理', '标签']);
  const dynamic = { ...before, proxyMode: 'dynamic', proxyGroupName: '香港' };
  assert.deepStrictEqual(changedFields(dynamic, { ...dynamic, proxyId: 'p9' }), [], '动态代理每次启动都会换节点');
  assert.deepStrictEqual(changedFields(dynamic, { ...dynamic, proxyGroupName: '日本' }), ['代理']);
});

test('批量删除中间有一个失败，后面的照删，并说清楚结果', { skip }, async () => {
  const { deleteEach } = require('../../frontend/src/mux/batchDelete.ts');
  const remove = async id => { if (id.startsWith('坏')) throw new Error('正在运行'); };
  const run = ids => deleteEach(ids, id => `实例${id}`, remove);
  assert.deepStrictEqual(await run(['一', '二']), { deleted: ['一', '二'], problem: '' });
  assert.deepStrictEqual(await run(['一', '坏1', '二']), { deleted: ['一', '二'], problem: '删除了 2 个，1 个没有删除：\n实例坏1：正在运行' });
  assert.deepStrictEqual(await run(['坏1']), { deleted: [], problem: '正在运行' }, '只删一个时和以前一样，直接显示原因');
  assert.match((await run(['坏1', '坏2', '坏3', '坏4', '坏5'])).problem, /另有 2 个/);
});
