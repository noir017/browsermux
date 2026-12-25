// 接管地址顺序的单测：node --test backend/internal/automation/assets/runner_shared.test.cjs
const test = require('node:test');
const assert = require('node:assert');
const { buildConnectEndpoints } = require('./runner_shared.cjs');

const UNIFIED = 'http://127.0.0.1:19876';
const payload = { launchBaseUrl: UNIFIED };

test('知道目标实例的端口时先直连，也不退回统一入口', () => {
  assert.deepStrictEqual(buildConnectEndpoints(payload, { cdpUrl: UNIFIED, debugPort: 9222 }), [
    'http://127.0.0.1:9222',
  ]);
  assert.deepStrictEqual(buildConnectEndpoints(payload, { cdpUrl: `${UNIFIED}/cdp/p-1`, debugPort: 9222 }), [
    'http://127.0.0.1:9222',
    `${UNIFIED}/cdp/p-1`,
  ]);
});

test('只有实例入口时不退回统一入口', () => {
  assert.deepStrictEqual(buildConnectEndpoints(payload, { cdpUrl: `${UNIFIED}/cdp/p-1` }), [`${UNIFIED}/cdp/p-1`]);
});

test('没有指定实例时仍然使用统一入口', () => {
  assert.deepStrictEqual(buildConnectEndpoints(payload, {}), [UNIFIED]);
  assert.deepStrictEqual(buildConnectEndpoints(payload, { cdpUrl: UNIFIED, debugPort: 0 }), [UNIFIED]);
  assert.deepStrictEqual(buildConnectEndpoints(payload, null), [UNIFIED]);
});
