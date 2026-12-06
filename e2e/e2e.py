"""share 前端端到端测试（在测试服务器上运行）。用法: python e2e.py <base_url> <user> <pass> <outdir>"""
import io, os, struct, sys, zipfile, zlib
from playwright.sync_api import sync_playwright, expect

BASE, USER, PW, OUT = sys.argv[1:5]
os.makedirs(OUT, exist_ok=True)
results = []


def check(name, cond, detail=""):
    results.append((name, bool(cond), detail))
    print(("PASS " if cond else "FAIL ") + name + (f"  [{detail}]" if detail and not cond else ""), flush=True)


def png(w, h, rgb):
    raw = b"".join(b"\x00" + bytes(rgb) * w for _ in range(h))
    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xFFFFFFFF)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b"")


def wait_until(page, js, timeout=10000):
    """循环调用 page.evaluate 等待条件成立（wait_for_function 会被页面 CSP 拦截）"""
    import time
    end = time.time() + timeout / 1000
    while time.time() < end:
        if page.evaluate(js):
            return
        page.wait_for_timeout(100)
    raise AssertionError("等待超时: " + js)


def toast_text(page):
    return " | ".join(page.locator("#toasts .toast .msg").all_inner_texts())


with sync_playwright() as p:
    browser = p.chromium.launch()
    ctx = browser.new_context(viewport={"width": 1280, "height": 800}, accept_downloads=True)
    page = ctx.new_page()
    errors = []
    page.on("console", lambda m: errors.append(m.text) if m.type == "error" else None)
    page.on("pageerror", lambda e: errors.append(str(e)))

    # 登录
    page.goto(BASE + "/login")
    page.fill("#u", USER); page.fill("#p", PW); page.click("#b")
    page.wait_for_url(BASE + "/")
    page.wait_for_selector("#list tr")
    check("登录后显示列表", page.locator("#list tr").count() >= 4)
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/01-list.png")

    # 新建文件夹：校验 + 成功
    page.click("#btnMkdir")
    expect(page.locator("#dlg")).to_be_visible()
    page.fill("#dlgInput", "a/b")
    check("新建文件夹：非法字符实时提示", "不能包含" in page.inner_text("#dlgErr"))
    page.fill("#dlgInput", "相册")
    check("新建文件夹：重名实时提示", "同名" in page.inner_text("#dlgErr"))
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/02-mkdir-dialog.png")
    page.fill("#dlgInput", "新建的文件夹")
    page.keyboard.press("Enter")
    page.wait_for_selector("text=已创建文件夹「新建的文件夹」")
    page.wait_for_selector("#list a:text-is('新建的文件夹')")
    check("新建文件夹成功并刷新列表", True)
    page.wait_for_timeout(300)
    check("对话框已关闭", not page.locator("#dlg").is_visible())

    # Esc 取消对话框
    page.click("#btnMkdir"); page.keyboard.press("Escape"); page.wait_for_timeout(300)
    check("Esc 关闭对话框", not page.locator("#dlg").is_visible())

    # 「⋯」菜单 → 重命名
    row = page.locator("#list tr", has=page.locator("a:text-is('说明.txt')"))
    row.locator("button[title='更多操作']").click()
    expect(page.locator("#menu")).to_be_visible()
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/03-more-menu.png")
    page.locator("#menu .mi", has_text="重命名").click()
    sel = page.evaluate("[document.getElementById('dlgInput').selectionStart, document.getElementById('dlgInput').selectionEnd]")
    check("重命名默认只选中主文件名", sel == [0, 2], str(sel))
    page.keyboard.type("readme")
    page.keyboard.press("Enter")
    page.wait_for_selector("#list a:text-is('readme.txt')")
    check("重命名成功", True)

    # 重命名到已存在名称：服务端/前端报错显示在对话框里
    row = page.locator("#list tr", has=page.locator("a:text-is('readme.txt')"))
    row.click(button="right")
    expect(page.locator("#menu")).to_be_visible()
    check("右键菜单标题是文件名", page.inner_text("#menu .mhead") == "readme.txt")
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/04-context-menu.png")
    page.keyboard.press("Escape")
    check("Esc 关闭菜单", not page.locator("#menu").is_visible())

    # 空白处右键
    page.mouse.click(5, 5)
    page.locator("#main").click(button="right", position={"x": 600, "y": 700})
    check("空白处右键菜单", page.locator("#menu .mi", has_text="新建文件夹").count() == 1)
    page.keyboard.press("Escape")

    # 多选：复选框 + Shift 连选
    names = page.locator("#list td.name a").all_inner_texts()
    page.locator("#list tr").nth(1).locator("input.ck").click()
    page.locator("#list tr").nth(3).locator("input.ck").click(modifiers=["Shift"])
    expect(page.locator("#selbar")).to_be_visible()
    cnt = page.inner_text("#selCount")
    check("Shift 连选 3 项", cnt.startswith("已选 3 项"), cnt)
    page.wait_for_timeout(350)
    hit = page.evaluate("(() => { const r = document.getElementById('selDel').getBoundingClientRect(); const e = document.elementFromPoint(r.x + r.width/2, r.y + r.height/2); return !!e && !!e.closest('#selDel'); })()")
    check("多选工具栏的删除按钮没有被通知遮挡", hit)
    check("表头复选框半选状态", page.evaluate("document.getElementById('ckAll').indeterminate"))
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/05-selection.png")
    chosen = names[1:4]
    with page.expect_download() as dl:
        page.click("#selDl")
    d = dl.value
    data = open(d.path(), "rb").read()
    zn = sorted({n.split("/")[0] for n in zipfile.ZipFile(io.BytesIO(data)).namelist()})
    check("批量下载 zip 内容正确", zn == sorted(chosen), f"{zn} vs {chosen}")
    check("批量下载文件名", d.suggested_filename == "share-3项.zip", d.suggested_filename)

    # Ctrl+A / Esc
    page.mouse.click(5, 300)
    page.keyboard.press("Control+a")
    check("Ctrl+A 全选", page.inner_text("#selCount").startswith(f"已选 {len(names)} 项"))
    page.keyboard.press("Escape")
    check("Esc 取消选择", not page.locator("#selbar").is_visible())

    # 批量删除
    for n in ("readme.txt", "新建的文件夹"):
        page.locator("#list tr", has=page.locator(f"a:text-is('{n}')")).locator("input.ck").click()
    page.click("#selDel")
    expect(page.locator("#dlg")).to_be_visible()
    check("批量删除对话框标题", page.inner_text("#dlgTitle") == "删除 2 项")
    check("批量删除提示文件夹内容", "文件夹里的所有内容" in page.inner_text("#dlgBody"))
    check("删除按钮是危险样式", "danger" in page.get_attribute("#dlgOk", "class"))
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/06-delete-dialog.png")
    page.click("#dlgOk")
    page.wait_for_selector("text=已删除 2 项")
    page.wait_for_timeout(300)
    left = page.locator("#list td.name a").all_inner_texts()
    check("批量删除成功", "readme.txt" not in left and "新建的文件夹" not in left, str(left))
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/07-toast.png")

    # 进入相册，网格模式 + 看图层
    page.locator("#list a:text-is('相册')").click()
    page.wait_for_selector("#list img.thumb")
    page.click("#btnView")
    page.wait_for_selector("#grid .cell img")
    wait_until(page, "[...document.querySelectorAll('#grid .cell img')].every(i => i.complete && i.naturalWidth > 0)")
    check("网格模式缩略图全部加载", True)
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/08-grid.png")
    page.locator("#grid .cell").first.locator(".pic").click()
    expect(page.locator("#lb")).to_be_visible()
    wait_until(page, "document.getElementById('lbLoading').hidden")
    check("看图层打开且加载提示已隐藏", page.inner_text("#lbCount") == "1 / 3")
    page.keyboard.press("ArrowRight"); wait_until(page, "document.getElementById('lbLoading').hidden")
    check("→ 切到下一张", page.inner_text("#lbCount") == "2 / 3")
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/09-lightbox.png")
    page.keyboard.press("Escape")
    check("Esc 关闭看图层", not page.locator("#lb").is_visible())

    # 网格右键 + 选择模式
    page.locator("#grid .cell").nth(1).click(button="right")
    check("网格右键菜单", page.locator("#menu .mi", has_text="查看图片").count() == 1)
    page.keyboard.press("Escape")
    page.locator("#grid .cell").nth(0).locator("input.ck").click()
    page.locator("#grid .cell").nth(2).locator(".pic").click()
    check("选择模式下点击卡片是选择", page.inner_text("#selCount").startswith("已选 2 项") and not page.locator("#lb").is_visible())
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/10-grid-select.png")
    page.keyboard.press("Escape")

    # 上传同名文件 → 覆盖确认
    page.set_input_files("#inFiles", files=[{"name": "red.png", "mimeType": "image/png", "buffer": png(40, 40, (0, 0, 255))}])
    expect(page.locator("#dlg")).to_be_visible()
    check("同名上传弹出覆盖确认", page.inner_text("#dlgTitle") == "覆盖已有项目？")
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/11-overwrite.png")
    page.click("#dlgOk")
    page.wait_for_selector("text=上传完成：1 个文件")
    check("覆盖上传成功", True)

    # 粘贴截图
    b = list(png(300, 200, (255, 160, 0)))
    page.evaluate("""(bytes) => {
        const f = new File([new Uint8Array(bytes)], 'image.png', { type: 'image/png' });
        const dt = new DataTransfer(); dt.items.add(f);
        document.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true }));
    }""", b)
    expect(page.locator("#dlg")).to_be_visible()
    v = page.input_value("#dlgInput")
    check("粘贴弹出确认框，按时间命名", v.startswith("paste-") and v.endswith(".png"), v)
    wait_until(page, "document.querySelector('#dlgBody .pv img') && document.querySelector('#dlgBody .pv img').naturalWidth === 300")
    check("粘贴预览图显示", True)
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/12-paste.png")
    page.keyboard.type("我的截图")
    page.keyboard.press("Enter")
    page.wait_for_selector("#grid .cap:text-is('我的截图.png')")
    check("粘贴上传成功并自动补扩展名", True)

    # 上传限速后取消
    cdp = ctx.new_cdp_session(page)
    cdp.send("Network.enable")
    cdp.send("Network.emulateNetworkConditions", {"offline": False, "latency": 50, "downloadThroughput": -1, "uploadThroughput": 2 * 1024 * 1024})
    page.set_input_files("#inFiles", files=[{"name": "big.bin", "mimeType": "application/octet-stream", "buffer": os.urandom(30 * 1024 * 1024)}])
    expect(page.locator("#panel")).to_be_visible()
    wait_until(page, "document.getElementById('psub').textContent.includes('/s')", timeout=15000)
    sub = page.inner_text("#psub")
    check("上传面板显示速度和剩余时间", "/s" in sub and "剩余约" in sub, sub)
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/13-upload-progress.png")
    page.click("#upCancel")
    page.wait_for_selector("text=已取消上传")
    check("取消上传", not page.locator("#panel").is_visible())
    cdp.send("Network.emulateNetworkConditions", {"offline": False, "latency": 0, "downloadThroughput": -1, "uploadThroughput": -1})
    page.wait_for_timeout(500)
    check("取消后没有留下文件", page.locator("#grid .cap:text-is('big.bin')").count() == 0)

    # ---------- 临时下载链接 ----------
    page.goto(BASE + "/#/")
    page.wait_for_timeout(300)
    if page.locator("#grid").is_visible():
        page.click("#btnView")  # 前面的测试切到了网格视图，这里切回列表
    page.wait_for_selector("#list a:text-is('notes.md')")
    page.locator("#list tr", has=page.locator("a:text-is('notes.md')")).locator("button[title='更多操作']").click()
    page.locator("#menu .mi", has_text="生成临时下载链接").click()
    expect(page.locator("#dlg")).to_be_visible()
    page.locator("#dlgBody .seg button", has_text="1 次").click()
    page.locator("#dlgBody .seg button", has_text="1 小时").click()
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/19-share-create.png")
    page.click("#dlgOk")
    page.wait_for_selector("#dlgTitle:text-is('链接已生成')")
    link = page.input_value("#dlgBody .linkrow input")
    check("生成临时链接", "/s/" in link and len(link.split("/s/")[1]) == 32, link)
    wait_until(page, "(() => { const i = document.querySelector('#dlgBody .qr img'); return i && i.naturalWidth > 0; })()")
    check("显示二维码", True)
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/20-share-result.png")
    page.click("#dlgOk")

    anon = browser.new_context(accept_downloads=True)  # 没有登录状态的新浏览器
    ap = anon.new_page()
    ap.on("pageerror", lambda e: errors.append("anon: " + str(e)))
    ap.goto(link)
    body = ap.inner_text("body")
    check("免登录打开下载页", "notes.md" in body and "还可以下载 1 次" in body, body[:200])
    ap.wait_for_timeout(200); ap.screenshot(path=f"{OUT}/21-share-page.png")
    with ap.expect_download() as dl:
        ap.click("a.dl")
    check("免登录下载内容正确", open(dl.value.path(), "rb").read() == b"# notes")
    r = anon.request.get(link + "/dl")
    check("下载次数用完后拒绝", r.status == 410 and "下载次数已用完" in r.text(), str(r.status))
    r = anon.request.get(BASE + "/api/list?path=/")
    check("免登录不能访问其他接口", r.status == 401)

    # 多选生成链接（打包 zip）
    page.locator("#list tr", has=page.locator("a:text-is('data.zip')")).locator("input.ck").click()
    page.locator("#list tr", has=page.locator("a:text-is('文档')")).locator("input.ck").click()
    page.click("#selShare")
    page.click("#dlgOk")
    page.wait_for_selector("#dlgTitle:text-is('链接已生成')")
    link2 = page.input_value("#dlgBody .linkrow input")
    page.click("#dlgOk")
    page.keyboard.press("Escape")
    r = anon.request.get(link2 + "/dl")
    zn = sorted(zipfile.ZipFile(io.BytesIO(r.body())).namelist())
    check("多选链接打包下载", r.status == 200 and "data.zip" in zn and "文档/a.pdf" in zn, str(zn))
    ap.goto(link2)
    ap.wait_for_timeout(200); ap.screenshot(path=f"{OUT}/22-share-page-multi.png")

    # 管理面板：列表 + 撤销（需要点两次确认）
    page.click("#btnShares")
    page.wait_for_selector("#dlgBody .sitem")
    check("管理面板列出 2 个链接", page.locator("#dlgBody .sitem").count() == 2,
          " / ".join(page.locator("#dlgBody .sitem").all_inner_texts()).replace("\n", " "))
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/23-share-manage.png")
    item = page.locator("#dlgBody .sitem", has_text="等 2 项")
    item.locator("button[title='撤销链接']").click()
    check("撤销需要再次确认", item.locator("button.armed").count() == 1)
    item.locator("button.armed").click()
    page.wait_for_selector("text=已撤销链接")
    check("撤销后列表剩 1 个", page.locator("#dlgBody .sitem").count() == 1)
    page.keyboard.press("Escape")
    r = anon.request.get(link2)
    check("撤销后链接失效", r.status == 404 and "链接无效" in r.text(), str(r.status))
    anon.close()

    # ---------- PWA ----------
    r = ctx.request.get(BASE + "/manifest.webmanifest")
    check("应用清单可访问", r.status == 200 and r.json()["name"] == "文件共享" and "share_target" in r.json())
    wait_until(page, "!!(navigator.serviceWorker && navigator.serviceWorker.controller)", 15000)
    check("Service Worker 已接管页面", True)
    # 模拟安卓系统分享：向 /share-target 提交文件，由 Service Worker 接住
    page.evaluate("""async () => {
        const fd = new FormData();
        fd.append('files', new File(['shared hello'], 'from-phone.txt', { type: 'text/plain' }));
        await fetch('/share-target', { method: 'POST', body: fd });
    }""")
    page.goto(BASE + "/?shared=1")
    page.wait_for_selector("#dlgTitle:text-is('上传分享的 1 个文件')")
    check("分享接收对话框，默认上一次的目录", page.input_value("#dlgInput") == "/", page.input_value("#dlgInput"))
    page.fill("#dlgInput", "/文档")
    page.keyboard.press("Enter")
    try:
        page.wait_for_selector("#list a:text-is('from-phone.txt')", timeout=2500)
    except Exception:
        print("诊断: url=", page.url, "toasts=", toast_text(page), "dlg=", page.locator("#dlg").is_visible(),
              page.inner_text("#dlgErr") if page.locator("#dlg").is_visible() else "", "errors=", errors, "cur=", page.evaluate("cur"), "grid=", page.evaluate("gridMode"),
              "names=", page.evaluate("entries.map(e => e.name)"), flush=True)
        raise
    check("分享的文件上传到指定目录", page.evaluate("cur") == "/文档", page.evaluate("cur"))
    check("地址栏去掉了 shared 参数", "shared" not in page.url, page.url)

    # 安装说明（无头浏览器不会触发系统安装窗口，这里检查说明对话框）
    page.evaluate("installEvt = null")
    page.click("#btnInstall")
    page.wait_for_selector("#dlgTitle:text-is('安装到桌面')")
    check("安装说明对话框", page.locator("#dlgBody ol.steps li").count() >= 2)
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/24-install.png")
    page.keyboard.press("Escape")

    # 断网时显示离线页
    ctx.set_offline(True)
    try:
        page.goto(BASE + "/")
    except Exception:
        pass
    check("断网显示离线提示页", "无法连接到文件共享服务" in page.inner_text("body"))
    ctx.set_offline(False)
    page.goto(BASE + "/")
    page.wait_for_selector("#list tr")

    # 退出登录确认框
    page.click("#btnLogout")
    check("退出登录有确认框", page.inner_text("#dlgTitle") == "退出登录")
    page.keyboard.press("Escape")

    # 深色模式 + 手机布局截图
    page.emulate_media(color_scheme="dark")
    page.goto(BASE + "/#/相册")
    page.wait_for_timeout(300)
    if page.locator("#grid").is_visible():
        page.click("#btnView")
    page.wait_for_selector("#list tr")
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/14-dark-list.png")
    page.locator("#list tr").nth(0).locator("button[title='更多操作']").click()
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/15-dark-menu.png")
    page.keyboard.press("Escape")
    page.locator("#list tr").nth(0).locator("input.ck").click()
    page.click("#selDel")
    page.wait_for_timeout(350); page.screenshot(path=f"{OUT}/16-dark-dialog.png")
    page.keyboard.press("Escape")

    m = browser.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=2, is_mobile=True, has_touch=True)
    m.add_cookies(ctx.cookies())
    mp = m.new_page()
    mp.on("pageerror", lambda e: errors.append(str(e)))
    mp.goto(BASE + "/#/相册")
    mp.wait_for_selector("#list tr")
    mp.wait_for_timeout(350); mp.screenshot(path=f"{OUT}/17-mobile-list.png")
    mp.goto(BASE + "/")
    mp.wait_for_selector("#list tr")
    mp.wait_for_timeout(350); mp.screenshot(path=f"{OUT}/18-mobile-root.png")

    check("浏览器控制台没有报错", not errors, " ; ".join(errors[:5]))
    browser.close()

failed = [r for r in results if not r[1]]
print(f"\n合计 {len(results)} 项，失败 {len(failed)} 项")
sys.exit(1 if failed else 0)
