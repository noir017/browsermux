// 标签页归谁用。
//
// 一个浏览器会同时被多个客户端（MCP 会话）操作，每个客户端有自己的当前标签页。
// 没有标识的调用共用一个，键是空串。
//
// 标签页用 CDP 的 targetId 认：会话断开重连后它不变，而 context.pages() 的顺序会变。

const { withTimeout } = require('./runner_page_refs.cjs');

const ID_TIMEOUT_MS = 2000;
// 多久没动静就不再算它占着标签页，与 Go 侧的 pageClientTTL 一致。
const CLIENT_TTL_MS = 30 * 60 * 1000;

function createTabStore(context, firstPage) {
  const clients = new Map();
  const ids = new WeakMap();
  let recent = firstPage || null; // 最近用过的标签页
  let front = firstPage || null; // 显示在最前面的标签页；刚连上时排第一的就是它
  context.on('page', (page) => {
    front = page;
  });

  const isLive = (page) => Boolean(page) && !page.isClosed();
  const live = () => context.pages().filter(isLive);

  // 取不到标识时返回空串，不影响操作本身。
  const idOf = async (page) => {
    if (!isLive(page)) {
      return '';
    }
    if (!ids.has(page)) {
      try {
        const cdp = await withTimeout(context.newCDPSession(page), ID_TIMEOUT_MS);
        const { targetInfo } = await withTimeout(cdp.send('Target.getTargetInfo'), ID_TIMEOUT_MS);
        cdp.detach().catch(() => {});
        ids.set(page, targetInfo.targetId);
      } catch {
        return '';
      }
    }
    return ids.get(page);
  };

  // page 为 undefined 表示还没用过，为 null 或已关闭表示自己的标签页没了。
  const client = (key) => {
    const name = String(key || '');
    const now = Date.now();
    for (const [other, item] of clients) {
      if (now - item.usedAt > CLIENT_TTL_MS) clients.delete(other);
    }
    if (!clients.has(name)) {
      clients.set(name, { page: undefined, seen: new WeakSet(), usedAt: now });
    }
    clients.get(name).usedAt = now;
    return clients.get(name);
  };

  const use = (owner, page) => {
    owner.page = page;
    owner.seen.add(page);
    recent = page;
  };

  const bringToFront = async (page) => {
    front = page;
    await page.bringToFront().catch(() => {});
  };

  // 后台标签页不出画面，截图会一直等到超时。
  const ensureFront = async (page) => {
    if (page !== front) await bringToFront(page);
  };

  const usedByOthers = (owner, page) => [...clients.values()].some((item) => item !== owner && item.page === page);

  const pick = (owner) => {
    if (isLive(owner.page)) {
      return owner.page;
    }
    if (owner.page === undefined) {
      // 新来的接着用最近用过的。同一个客户端重新连上来也是新会话，要能接着原来的页面操作。
      return isLive(recent) ? recent : live()[0] || null;
    }
    // 自己的标签页关了：换一个，但不占用别的客户端正在用的，除非自己也用过。
    return live().find((page) => owner.seen.has(page) || !usedByOthers(owner, page)) || null;
  };

  const current = async (owner) => {
    const page = pick(owner) || (await context.newPage());
    use(owner, page);
    return page;
  };

  // 会话重建后，让每个客户端回到自己的标签页。
  const restore = async (clientTabs) => {
    const saved = Object.entries(clientTabs || {});
    if (saved.length === 0) {
      return;
    }
    const byId = new Map();
    await Promise.all(live().map(async (page) => byId.set(await idOf(page), page)));
    for (const [key, id] of saved) {
      const owner = client(key);
      owner.page = byId.get(id) || null;
      if (owner.page) owner.seen.add(owner.page);
    }
  };

  return { live, idOf, client, use, pick, current, restore, bringToFront, ensureFront };
}

module.exports = {
  createTabStore,
};
