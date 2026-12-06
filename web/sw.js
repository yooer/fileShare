// fileShare 的 Service Worker（只在 HTTPS 或 localhost 下生效）
// 1. 打开页面时网络优先，断网时显示离线提示页；文件列表和文件内容一律不缓存
// 2. 图标和静态脚本缓存优先
// 3. 安卓"分享到 → 文件共享"：接住系统分享过来的文件，暂存后交给页面上传
const VERSION = 'v1';
const STATIC = 'static-' + VERSION;
const INBOX = 'share-inbox';
const PRECACHE = ['/offline.html', '/icons/icon.svg', '/icons/icon-192.png', '/static/qrcode.js'];

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(STATIC).then((c) => c.addAll(PRECACHE)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil((async () => {
    for (const k of await caches.keys()) if (k !== STATIC && k !== INBOX) await caches.delete(k);
    await self.clients.claim();
  })());
});

self.addEventListener('fetch', (e) => {
  const req = e.request, url = new URL(req.url);
  if (url.origin !== location.origin) return;
  if (req.method === 'POST' && url.pathname === '/share-target') { e.respondWith(receiveShare(req)); return; }
  if (req.method !== 'GET') return;
  if (req.mode === 'navigate') {
    e.respondWith(fetch(req).catch(() => caches.match('/offline.html')));
    return;
  }
  if (url.pathname.startsWith('/icons/') || url.pathname.startsWith('/static/')) {
    e.respondWith(caches.open(STATIC).then(async (c) => {
      const hit = await c.match(req);
      if (hit) return hit;
      const res = await fetch(req);
      if (res.ok) c.put(req, res.clone());
      return res;
    }));
  }
});

// 系统分享过来的文件先存进缓存，再跳转到首页由页面弹出上传对话框（页面那边要登录，Service Worker 这里不需要）
async function receiveShare(req) {
  try {
    const fd = await req.formData();
    const files = fd.getAll('files').filter((f) => f && typeof f === 'object' && 'name' in f);
    const text = [fd.get('title'), fd.get('text'), fd.get('url')].filter(Boolean).join('\n');
    const c = await caches.open(INBOX);
    for (const k of await c.keys()) await c.delete(k);
    let i = 0;
    for (const f of files) {
      await c.put('/__inbox/' + (i++), new Response(f, { headers: {
        'Content-Type': f.type || 'application/octet-stream', 'X-Name': encodeURIComponent(f.name || 'file'),
      } }));
    }
    if (!files.length && text) {
      // 只分享了文字或网址：保存成一个文本文件
      await c.put('/__inbox/0', new Response(text, { headers: { 'Content-Type': 'text/plain; charset=utf-8', 'X-Name': '' } }));
    }
  } catch (err) {
    // 读取失败时照常回到首页
  }
  return Response.redirect('/?shared=1', 303);
}
