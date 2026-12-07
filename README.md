# fileShare

一个用 Go 写的**轻量自托管文件共享服务**：一个可执行文件，网页界面内置，不依赖数据库，也不依赖任何第三方 Go 库。部署到自己的服务器上，就能在任何设备的浏览器里上传、浏览、预览和下载文件。

![列表视图](docs/screenshots/list.png)

## 目录

- [功能](#功能)
- [截图](#截图)
- [快速开始](#快速开始)
- [部署教程](#部署教程)
  - [1. 准备服务器](#1-准备服务器)
  - [2. 下载程序](#2-下载程序)
  - [3. 设置账号密码](#3-设置账号密码)
  - [4. 试运行](#4-试运行)
  - [5. 注册为系统服务（开机自启）](#5-注册为系统服务开机自启)
  - [6. 开放防火墙端口](#6-开放防火墙端口)
  - [7. 配置 HTTPS（强烈推荐）](#7-配置-https强烈推荐)
  - [8. 安装到桌面](#8-安装到桌面)
  - [9. 日常维护](#9-日常维护)
- [临时下载链接](#临时下载链接)
- [命令行参数](#命令行参数)
- [HTTP 接口](#http-接口)
- [安全说明](#安全说明)
- [开发与测试](#开发与测试)
- [项目结构](#项目结构)
- [许可证](#许可证)

## 功能

**文件管理**
- 上传单个或多个文件、整个文件夹，支持拖拽到页面上传，保留原来的目录结构
- 在网页上按 **Ctrl+V** 粘贴截图或复制的文件即可上传；截图会自动按时间命名，上传前可以预览和改名
- 新建文件夹、重命名、删除；多选（复选框，Shift 连选，Ctrl+A 全选）后可以批量下载或批量删除
- 下载文件支持断点续传；下载文件夹或多选的项目时，服务端边打包边输出 zip，不占用临时空间
- 每一项都能"复制路径"，复制的是服务器上的绝对路径，方便在服务器上用脚本或 AI 助手直接读取

**临时下载链接（免登录）**
- 给文件、文件夹或多选的项目生成一个链接，对方**不用登录**就能下载；文件夹和多个项目会打包成 zip
- 可以设置有效期（1 小时 / 1 天 / 7 天 / 30 天 / 永久）和下载次数（不限 / 1 次 / 5 次 / 自定义）
- 对方打开链接看到的是下载页，显示文件信息和图片预览；另外提供直链，可以用 wget、curl 下载，单个文件支持断点续传
- 生成链接时同时显示二维码，手机扫码就能下载；所有链接都可以在管理面板里查看、复制和随时撤销

**浏览与预览**
- 列表和网格两种视图；图片显示缩略图，由服务端生成并缓存，能按 EXIF 自动纠正照片方向
- 点击图片在当前页面全屏查看，可以用 ‹ ›、键盘 ← →、手机左右滑动切换图片
- 文本、代码、PDF、音视频可以直接在浏览器里预览

**交互体验**
- 右键菜单，以及每行的「⋯」菜单
- 所有确认和输入都用页面内的对话框；新建和重命名时实时校验名称；同名文件覆盖前会先确认
- 上传有进度条，显示速度和剩余时间，可以中途取消
- 支持深色模式，手机上也能正常使用
- 可以**安装到桌面**（PWA），有独立窗口和图标；安卓上安装后，可以在相册或文件管理器里「分享」给文件共享，直接上传

**安全**
- 账号密码登录，密码用 PBKDF2-SHA256 哈希保存；同一 IP 连续输错 5 次密码锁定 15 分钟
- 文件访问全部经过 Go 的 `os.Root`，可以阻止 `../` 和符号链接逃出存储目录
- 防 CSRF；预览文本和 SVG 时会隔离运行，上传的 HTML 页面不会执行脚本
- 内置 HTTPS（Go 标准库），同一端口的 HTTP 请求自动跳转到 HTTPS；证书续期后自动加载，不用重启

## 截图

| 网格视图 | 右键菜单 |
|---|---|
| ![网格视图](docs/screenshots/grid.png) | ![右键菜单](docs/screenshots/context-menu.png) |
| **删除确认** | **Ctrl+V 粘贴上传** |
| ![删除确认](docs/screenshots/delete-dialog.png) | ![粘贴上传](docs/screenshots/paste.png) |
| **生成临时下载链接** | **对方看到的下载页（免登录）** |
| ![临时下载链接](docs/screenshots/share-link.png) | ![下载页](docs/screenshots/share-page.png) |
| **深色模式** | **手机** |
| ![深色模式](docs/screenshots/dark.png) | <img src="docs/screenshots/mobile.png" width="260" alt="手机"> |

## 快速开始

到 [Releases 页面](https://github.com/yooer/fileShare/releases/latest) 下载对应平台的压缩包，解压后就能运行，不需要安装 Go 或任何依赖。

| 平台 | 文件 |
|---|---|
| Linux x86_64（大多数云服务器和 PC） | `fileShare_<版本>_linux_amd64.tar.gz` |
| Linux ARM 64 位（ARM 云服务器、树莓派 4/5） | `fileShare_<版本>_linux_arm64.tar.gz` |
| Linux ARM 32 位（老款树莓派） | `fileShare_<版本>_linux_armv7.tar.gz` |
| Windows | `fileShare_<版本>_windows_amd64.zip` |
| macOS（Intel / M 系列） | `fileShare_<版本>_darwin_amd64.tar.gz` / `fileShare_<版本>_darwin_arm64.tar.gz` |

```bash
# 以 Linux x86_64 为例，<版本> 换成 Releases 页面上的版本号，比如 v1.0.0
wget https://github.com/yooer/fileShare/releases/download/<版本>/fileShare_<版本>_linux_amd64.tar.gz
tar -xzf fileShare_<版本>_linux_amd64.tar.gz      # 解压出 fileShare 目录
cd fileShare
./share passwd          # 设置用户名和密码，保存到 auth.json
./share                 # 默认监听 8090 端口，文件存放在 ./data
```

Windows 解压后在命令提示符或 PowerShell 里运行 `share.exe passwd` 和 `share.exe`。

也可以从源码编译（需要 Go 1.25 或更高版本）：`git clone https://github.com/yooer/fileShare.git && cd fileShare && go build -o share .`

浏览器打开 `http://服务器IP:8090`，登录后就能使用。要长期运行，请继续看下面的部署教程。

## 部署教程

下面以 **Ubuntu / Debian** 为例，其他 Linux 发行版的步骤基本相同。整个过程大约需要 10 分钟。

### 1. 准备服务器

- 一台 Linux 服务器（云服务器、家里的电脑或树莓派都可以），x86_64、ARM64 或 32 位 ARMv7 架构
- 内存建议 1GB 以上（生成超大图片的缩略图时比较占内存），磁盘空间取决于你要存多少文件
- 用一个**普通用户**登录（不建议用 root 运行服务），下面以用户 `ubuntu` 为例

### 2. 下载程序

**方式 A：下载编译好的版本（推荐）**

先确认服务器架构：

```bash
uname -m      # x86_64 → amd64；aarch64 → arm64；armv7l → armv7
```

到 [Releases 页面](https://github.com/yooer/fileShare/releases/latest) 找到最新版本号，下载并解压到家目录：

```bash
cd ~
VER=v1.0.0          # 换成最新版本号
ARCH=amd64          # 换成上一步查到的架构
wget https://github.com/yooer/fileShare/releases/download/$VER/fileShare_${VER}_linux_${ARCH}.tar.gz
tar -xzf fileShare_${VER}_linux_${ARCH}.tar.gz     # 解压出 ~/fileShare 目录
rm fileShare_${VER}_linux_${ARCH}.tar.gz
~/fileShare/share -version                        # 显示版本号说明程序可以运行
```

压缩包里有程序 `share`、README 和 `deploy/`（systemd 服务和证书续期的模板）。程序是静态编译的，不依赖系统库，各种发行版都能直接运行。

> 国内服务器访问 GitHub 慢的话，可以先在自己电脑上下载，再用 `scp` 上传到服务器后解压。想确认下载的文件完整，可以同时下载 `SHA256SUMS`，运行 `sha256sum -c SHA256SUMS --ignore-missing`。

**方式 B：从源码编译**

Go 只在编译时需要，编译出来的 `share` 是独立的可执行文件，运行时不需要 Go。

```bash
# 安装 Go（版本号可以在 https://go.dev/dl/ 查最新的）
cd /tmp
wget https://go.dev/dl/go1.25.0.linux-amd64.tar.gz      # ARM 服务器把 amd64 换成 arm64
sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.25.0.linux-amd64.tar.gz
echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.bashrc && source ~/.bashrc
go version

# 拉代码并编译
cd ~
git clone https://github.com/yooer/fileShare.git
cd fileShare
go build -o share .
```

> 国内服务器下载慢的话，可以从 `https://golang.google.cn/dl/` 下载 Go。程序不依赖第三方库，所以编译时不需要配置 GOPROXY。

也可以在自己电脑上交叉编译后上传：`GOOS=linux GOARCH=arm64 go build -o share .`（`GOARCH` 按服务器架构选择）。

### 3. 设置账号密码

```bash
cd ~/fileShare
./share passwd
```

按提示输入用户名，再输入两次密码（至少 8 位，输入时屏幕上不显示）。账号保存在 `auth.json` 里，存的是哈希值而不是明文，文件权限是 `600`。

### 4. 试运行

```bash
./share -addr :8090
```

看到 `share v1.0.0 已启动（HTTP）: 监听 :8090 ...` 说明启动成功。在浏览器打开 `http://服务器IP:8090` 测试登录和上传，确认没问题后按 `Ctrl+C` 停止，接着注册为服务。

> 如果浏览器打不开，多半是防火墙没放行，先看第 6 步。

### 5. 注册为系统服务（开机自启）

用 systemd **用户服务**运行，不需要 root 权限，程序崩溃后会自动重启。

```bash
mkdir -p ~/.config/systemd/user
cp ~/fileShare/deploy/share.service ~/.config/systemd/user/
# 如果程序不在 ~/fileShare，先编辑这个文件里的 WorkingDirectory 和 ExecStart 两处路径

systemctl --user daemon-reload
systemctl --user enable --now share       # 立即启动，并设置开机自启
sudo loginctl enable-linger $USER         # 让服务在你退出 SSH 登录后继续运行（重要）

systemctl --user status share             # 查看状态，看到 active (running) 即成功
```

想改端口、上传上限等参数，编辑 `~/.config/systemd/user/share.service` 里的 `ExecStart` 这一行，然后运行：

```bash
systemctl --user daemon-reload && systemctl --user restart share
```

### 6. 开放防火墙端口

```bash
# Ubuntu / Debian（ufw）
sudo ufw allow 8090/tcp

# CentOS / Rocky（firewalld）
sudo firewall-cmd --permanent --add-port=8090/tcp && sudo firewall-cmd --reload
```

**云服务器**（阿里云、腾讯云、AWS 等）还需要在控制台的**安全组**里放行 TCP 8090 端口。

> 如果按第 7 步的方式 B 配置了反向代理，就**不要**对外开放 8090，只开放 80 和 443。

### 7. 配置 HTTPS（强烈推荐）

直接用 HTTP 访问时，密码和文件都是明文传输；而且浏览器只允许 HTTPS 网站**安装到桌面**、使用**安卓分享**。下面两种方式任选一种：

| | 方式 A：内置 HTTPS（推荐） | 方式 B：反向代理（Caddy / Nginx） |
|---|---|---|
| 需要域名吗 | 不需要，可以用 sslip.io 的免费域名 | 需要自己的域名（也可以用 sslip.io） |
| 访问端口 | 继续用 8090，例如 `https://1-2-3-4.sslip.io:8090` | 443，例如 `https://files.example.com` |
| 占用 80/443 | 只在**申请和续期证书**时临时占用 80 端口几秒钟（大约 60 天一次） | 一直占用 80 和 443 |
| 额外软件 | lego（单个可执行文件，用来申请证书） | Caddy 或 Nginx |

#### 方式 A：内置 HTTPS + 免费证书（不用买域名）

fileShare 自己提供 HTTPS，证书用 [lego](https://github.com/go-acme/lego) 向 Let's Encrypt 免费申请。

**A-1. 选一个域名**

没有域名的话，可以直接用 [sslip.io](https://sslip.io)：把服务器 IP 里的点换成横线，后面加上 `.sslip.io`，比如 IP 是 `1.2.3.4`，域名就是 `1-2-3-4.sslip.io`。它会自动解析回这个 IP，**不用注册**。下面的命令都用 `1-2-3-4.sslip.io` 举例，请换成你自己的域名。

> 也可以用 [DuckDNS](https://www.duckdns.org) 这类免费域名服务，或者自己的域名。

**A-2. 安装 lego 并申请证书**

```bash
# 下载 lego（版本号可以在 https://github.com/go-acme/lego/releases 查最新的；ARM 服务器把 amd64 换成 arm64）
cd /tmp
wget https://github.com/go-acme/lego/releases/download/v5.7.0/lego_v5.7.0_linux_amd64.tar.gz
tar xzf lego_v5.7.0_linux_amd64.tar.gz lego && sudo install -m 755 lego /usr/local/bin/lego

# 申请证书需要临时用一下 80 端口（Let's Encrypt 规定只能通过 80 或 443 验证）
sudo ufw allow 80/tcp          # 云服务器还要在安全组里放行 TCP 80
sudo lego run --accept-tos --path /etc/lego --http --http.address :80 -d 1-2-3-4.sslip.io
```

看到 `Server responded with a certificate` 就说明申请成功了，证书保存在 `/etc/lego/certificates/`。

> 申请证书时如果 80 端口被其他程序占用，会提示 `address already in use`。可以先停掉那个程序，或者改用方式 B。

**A-3. 把证书交给 fileShare，并设置自动续期**

```bash
cd ~/fileShare
# 部署脚本：把证书复制到 fileShare 的 tls/ 目录。先修改脚本开头的 DOMAIN、RUN_USER、DST 三个变量
sudo install -m 755 deploy/cert/share-cert-deploy /usr/local/sbin/share-cert-deploy
sudo nano /usr/local/sbin/share-cert-deploy
sudo /usr/local/sbin/share-cert-deploy          # 先手动执行一次
ls -l tls/                                      # 应该能看到 cert.pem 和 key.pem

# 自动续期：每天检查一次，证书剩余约 1/3 有效期时才会真正续期
sudo cp deploy/cert/share-cert-renew.service deploy/cert/share-cert-renew.timer /etc/systemd/system/
sudo sed -i 's/1-2-3-4.sslip.io/你的域名/' /etc/systemd/system/share-cert-renew.service
sudo systemctl daemon-reload && sudo systemctl enable --now share-cert-renew.timer
sudo systemctl start share-cert-renew.service && sudo journalctl -u share-cert-renew -n 3   # 测试一次，会显示 Skip renewal
```

续期成功后，fileShare 会**自动加载新证书**，不用重启。如果续期那天 80 端口刚好被占用，第二天会自动重试；证书有效期 90 天，续期从第 60 天开始，有 30 天的缓冲时间。

**A-4. 启用 HTTPS**

编辑 `~/.config/systemd/user/share.service`，把 `ExecStart` 改成（加上最后两个参数）：

```ini
ExecStart=%h/fileShare/share -addr :8090 -root data -auth auth.json -shares shares.json -max-upload 2GB -tls-cert tls/cert.pem -tls-key tls/key.pem
```

```bash
systemctl --user daemon-reload && systemctl --user restart share
journalctl --user -u share -n 1        # 应该显示「share 已启动（HTTPS…）」
```

现在打开 `https://1-2-3-4.sslip.io:8090` 就是 HTTPS 了。用旧地址 `http://1.2.3.4:8090` 访问时，会**自动跳转**到新的 https 地址，以前的书签不会失效。

> 注意：要用**域名**访问。直接用 `https://1.2.3.4:8090` 访问时，浏览器会提示证书和地址不匹配。

#### 方式 B：反向代理（Caddy / Nginx）

**B-1. 让 fileShare 只监听本机，并信任反向代理**

编辑 `~/.config/systemd/user/share.service`，把 `ExecStart` 改成：

```ini
ExecStart=%h/fileShare/share -addr 127.0.0.1:8090 -trust-proxy -root data -auth auth.json -shares shares.json -max-upload 2GB
```

```bash
systemctl --user daemon-reload && systemctl --user restart share
sudo ufw delete allow 8090/tcp      # 8090 不再需要对外开放
```

> `-trust-proxy` 的作用：让程序从反向代理传来的 `X-Forwarded-For` 请求头里取用户的真实 IP。不开的话，所有请求看起来都来自 `127.0.0.1`，一个人连续输错密码就会把**所有人**都锁在外面。这个参数**必须**和 `-addr 127.0.0.1:端口` 一起用，否则别人可以伪造请求头。

**B-2（Caddy，最简单，自动申请和续期证书）**

```bash
sudo apt install -y caddy
sudo tee /etc/caddy/Caddyfile >/dev/null <<'EOF'
files.example.com {
    reverse_proxy 127.0.0.1:8090
}
EOF
sudo systemctl reload caddy
sudo ufw allow 80/tcp && sudo ufw allow 443/tcp
```

把 `files.example.com` 换成你的域名。打开 `https://你的域名` 就能访问，证书由 Caddy 自动申请并续期。Caddy 默认不限制上传大小，也不会缓存上传的内容，不需要额外配置。

**B-2（Nginx）**

```nginx
server {
    listen 443 ssl http2;
    server_name files.example.com;
    ssl_certificate     /etc/letsencrypt/live/files.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/files.example.com/privkey.pem;

    client_max_body_size 0;            # 不限制上传大小（程序自己有 -max-upload 限制）
    proxy_request_buffering off;       # 上传时直接转发，不先缓存到 Nginx 的磁盘
    proxy_buffering off;               # 下载和 zip 打包时直接转发
    proxy_read_timeout 1h;
    proxy_send_timeout 1h;

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
server {
    listen 80;
    server_name files.example.com;
    return 301 https://$host$request_uri;
}
```

证书可以用 `sudo apt install certbot python3-certbot-nginx && sudo certbot --nginx -d files.example.com` 申请。

### 8. 安装到桌面

配置好 HTTPS 后，可以把文件共享安装成桌面应用：有独立窗口和图标，不显示浏览器地址栏，用起来和普通软件一样。

- **电脑（Chrome / Edge）**：点地址栏右侧的「安装」图标，或者点页面顶栏的「安装到桌面」按钮
- **安卓（Chrome）**：菜单 →「安装应用」。安装后，在相册或文件管理器里选中文件 →「分享」→「文件共享」，就能直接上传
- **iPhone / iPad（Safari）**：分享按钮 →「添加到主屏幕」

页面顶栏的「安装到桌面」按钮会根据你用的浏览器显示具体步骤。

> 浏览器规定只有 **HTTPS** 网站才能安装成应用、接收安卓分享。用 HTTP 访问时，只能在 Chrome 或 Edge 的菜单里创建普通快捷方式。

### 9. 日常维护

| 操作 | 命令 |
|---|---|
| 查看状态 | `systemctl --user status share` |
| 查看实时日志 | `journalctl --user -u share -f` |
| 重启 | `systemctl --user restart share` |
| 修改密码 | `cd ~/fileShare && ./share passwd && systemctl --user restart share`（所有已登录的设备都要重新登录） |
| 查看版本 | `~/fileShare/share -version` |
| 升级到新版本 | 下载的版本：按第 2 步下载新版本，解压到同一个位置（只会覆盖程序、README 和 `deploy/`，`data/`、`auth.json` 等数据不受影响），然后 `systemctl --user restart share`<br>源码编译的版本：`cd ~/fileShare && git pull && go build -o share . && systemctl --user restart share` |
| 清理缩略图缓存 | `rm -rf ~/fileShare/cache`（会自动重新生成） |
| 查看证书到期时间 | `openssl x509 -in ~/fileShare/tls/cert.pem -noout -enddate` |
| 查看自动续期状态 | `systemctl list-timers share-cert-renew.timer` 和 `sudo journalctl -u share-cert-renew -n 5` |
| 备份 | 备份 `data/`（所有文件）、`auth.json`（账号）和 `shares.json`（临时链接）即可；`cache/` 不用备份 |

## 临时下载链接

在文件或文件夹的「⋯」菜单、右键菜单里选「**生成临时下载链接**」，或者多选后点顶部的「分享链接」：

1. 选择有效期和下载次数，点「生成链接」
2. 链接会自动复制到剪贴板，同时显示二维码
3. 把链接发给对方。对方打开后看到下载页，**不用登录**，点「下载」就行

![链接管理](docs/screenshots/share-manage.png)

点顶栏的 🔗 按钮，可以查看所有有效的链接：剩余时间、已下载次数。可以复制链接，也可以随时**撤销**（为防止误点，需要点两次确认）。

几点说明：
- 链接地址形如 `https://你的域名:8090/s/<32 位随机码>`，随机码有 128 位，无法被猜到。直链是在后面加 `/dl`。
- 链接指向文件的**路径**。文件被删除或改名后，链接会提示"文件已不存在"。
- 计数规则：只有从头开始的完整下载才算一次；打开下载页、断点续传、`HEAD` 请求都不计数。下载次数用完后的 6 小时内，仍然允许续传没下完的文件。
- 过期的链接会自动清理。链接保存在 `shares.json` 里，服务重启后仍然有效。修改登录密码**不会**让已分享的链接失效，要让链接失效请撤销。
- 免登录只能访问链接指定的文件，访问其他接口仍然需要登录。

## 命令行参数

```
./share [参数]                启动服务
./share passwd [-auth 文件]   设置账号密码
./share -version              显示版本号
```

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-addr` | `:8090` | 监听地址。放在反向代理后面时用 `127.0.0.1:8090` |
| `-root` | `data` | 文件存储目录，不存在会自动创建 |
| `-auth` | `auth.json` | 账号配置文件 |
| `-cache` | `cache` | 缩略图缓存目录，不能放在存储目录里 |
| `-max-upload` | `2GB` | 单次上传请求的大小上限，也就是单个文件的大小上限（网页会自动把多个文件分批上传），可以写 `500MB`、`10GB` 等 |
| `-session-ttl` | `168h` | 登录有效期，默认 7 天 |
| `-shares` | `shares.json` | 临时下载链接的保存文件，不能放在存储目录里 |
| `-tls-cert` | 无 | TLS 证书文件（PEM）。和 `-tls-key` 一起设置后启用内置 HTTPS，详见[第 7 步方式 A](#方式-a内置-https--免费证书不用买域名) |
| `-tls-key` | 无 | TLS 私钥文件（PEM） |
| `-trust-proxy` | 关闭 | 部署在反向代理后面时开启，详见[第 7 步方式 B](#方式-b反向代理caddy--nginx) |

## HTTP 接口

网页用的就是这些接口，你也可以在脚本里直接调用。除了登录接口，其他接口都需要登录 Cookie。修改类接口（POST）还必须带 `X-Share: 1` 请求头，用来防止 CSRF。

```bash
# 登录，Cookie 保存到 cj.txt
curl -c cj.txt -H 'X-Share: 1' -H 'Content-Type: application/json' \
     -d '{"username":"你的用户名","password":"你的密码"}' http://localhost:8090/api/login

# 列目录
curl -b cj.txt 'http://localhost:8090/api/list?path=/文档'

# 上传到 /文档（每个 file 前面的 path 是相对路径，可以带子目录）
curl -b cj.txt -H 'X-Share: 1' 'http://localhost:8090/api/upload?path=/文档' \
     -F path=报告.pdf -F file=@报告.pdf

# 下载文件；如果是文件夹，会打包成 zip
curl -b cj.txt -OJ 'http://localhost:8090/dl/文档/报告.pdf'
```

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/login` | 登录 `{"username","password"}` |
| POST | `/api/logout` | 退出登录 |
| GET | `/api/list?path=/a` | 列目录 |
| POST | `/api/upload?path=/a` | 上传，multipart 格式，可以重复多组 `path` 和 `file` 字段 |
| POST | `/api/mkdir` | 新建文件夹 `{"path":"/a/b","parents":false}` |
| POST | `/api/rename` | 重命名或移动 `{"from":"/a/x","to":"/a/y"}` |
| POST | `/api/delete` | 删除 `{"path":"/a/x"}` 或 `{"paths":["/a/x","/a/y"]}` |
| GET | `/dl/<路径>` | 下载文件（支持断点续传），或把文件夹打包成 zip 下载 |
| GET | `/zip?dir=/a&n=x&n=y` | 把同一目录下的多个项目打包成一个 zip 下载 |
| GET | `/view/<路径>` | 在浏览器里预览 |
| GET | `/thumb/<路径>` | 图片缩略图 |
| GET | `/api/shares` | 列出临时下载链接 |
| POST | `/api/shares` | 生成临时下载链接 `{"dir":"/a","names":["x","y"],"ttl":86400,"maxDownloads":0}`，`ttl` 单位是秒，0 表示永久；`maxDownloads` 为 0 表示不限 |
| POST | `/api/shares/revoke` | 撤销链接 `{"id":"..."}` |
| GET | `/s/<id>` | 下载页（**免登录**） |
| GET | `/s/<id>/dl` | 直接下载（**免登录**） |

## 安全说明

- **建议一定要配 HTTPS**（见部署教程第 7 步）。不配的话，登录密码、文件内容和临时下载链接都是明文传输。
- 临时下载链接任何人拿到都能下载，请只发给需要的人；不用了就及时撤销，或者设置较短的有效期和下载次数。下载页禁止搜索引擎收录。
- 程序只有一个账号，适合个人或小团队使用，不支持多用户权限。
- 上传同名文件会**直接覆盖**（网页上会先确认）；删除**不能恢复**，重要文件请定期备份 `data/`。
- 预览文本和 SVG 时，响应会带 `Content-Security-Policy: sandbox`，HTML 只显示源码，所以上传的网页不能在本站里执行脚本。
- 登录 Cookie 是 `HttpOnly` + `SameSite=Lax`，HTTPS 下还会加上 `Secure`。修改密码后，所有旧的登录状态都会失效。

## 开发与测试

```bash
go vet . && go test .        # 单元测试：缩略图、EXIF、打包、批量删除、临时链接、内置 HTTPS、代理 IP 识别等
```

> 用 `go test .`，**不要**用 `go test ./...`。`./...` 会扫描 `data/` 目录，把用户上传的文件也当成代码，遇到中文目录名就会报错。

**前端端到端测试**：用 Playwright 驱动真实的 Chromium 浏览器，把登录、新建、重命名、右键菜单、多选下载和删除、网格视图、看图、覆盖确认、粘贴上传、取消上传、临时链接（包括在没有登录的浏览器里下载）、PWA 和安卓分享接收、离线页等功能都实际操作一遍，共 56 项检查，并生成截图。

```bash
python3 -m venv ~/tools/pwvenv
~/tools/pwvenv/bin/pip install playwright
~/tools/pwvenv/bin/python -m playwright install --with-deps chromium

SHARE_DIR=$PWD bash e2e/run.sh          # 截图保存在 ~/share-e2e-shots/
```

脚本会用临时账号、临时数据和 18090 端口另外启动一个实例，不会影响正在运行的服务。

**发布新版本**：推送一个 `v` 开头的标签，GitHub Actions 会先跑单元测试，再编译所有平台，然后发布到 Releases：

```bash
git tag v1.0.1 && git push origin v1.0.1
```

本地打包可以运行 `scripts/release.sh v1.0.1`，结果在 `dist/` 目录。

## 项目结构

```
├── main.go            启动入口、命令行参数
├── server.go          路由、登录、鉴权、CSRF、日志
├── handlers.go        列目录、上传、下载、zip 打包、预览、新建、重命名、删除
├── thumb.go           缩略图生成：缩放、EXIF 方向、缓存
├── auth.go            账号密码（PBKDF2）、登录 Cookie 签名、登录失败限制、passwd 子命令
├── shares.go          临时下载链接：保存、过期和次数限制、免登录下载页
├── tls.go             内置 HTTPS：同一端口区分 HTTP/HTTPS、证书自动重新加载
├── web/               网页界面，编译时打包进程序
│   ├── index.html     主界面
│   ├── login.html     登录页
│   ├── share.html     临时链接下载页（模板）
│   ├── sw.js          Service Worker（离线页、安卓分享接收）
│   ├── manifest.webmanifest、offline.html、icons/   PWA 清单、离线页、图标
│   └── static/qrcode.js   二维码库（qrcode-generator，MIT 协议）
├── deploy/            systemd 服务模板；cert/ 里是证书部署和自动续期的模板
├── scripts/release.sh 交叉编译所有平台并打包到 dist/
├── .github/workflows/ 推送 v* 标签时自动编译并发布到 Releases
├── e2e/               Playwright 端到端测试
├── docs/screenshots/  README 截图
├── LICENSE            MIT 许可证
└── *_test.go          单元测试
```

运行时会生成以下文件，都已加入 `.gitignore`：`share`（程序本身）、`data/`（上传的文件）、`auth.json`（账号）、`shares.json`（临时链接）、`cache/`（缩略图缓存）、`tls/`（证书）。

## 许可证

[MIT](LICENSE)。可以自由使用、修改和分发，包括商业用途，只需要保留原来的版权声明和许可证文本。
