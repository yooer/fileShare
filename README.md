# fileShare

一个用 Go 写的**轻量自托管文件共享服务**：一个可执行文件，网页界面内置，不依赖数据库，也不依赖任何第三方 Go 库。部署到自己的服务器上，就能在任何设备的浏览器里上传、浏览、预览和下载文件。

![列表视图](docs/screenshots/list.png)

## 目录

- [功能](#功能)
- [截图](#截图)
- [快速开始](#快速开始)
- [部署教程](#部署教程)
  - [1. 准备服务器](#1-准备服务器)
  - [2. 安装 Go 并编译](#2-安装-go-并编译)
  - [3. 设置账号密码](#3-设置账号密码)
  - [4. 试运行](#4-试运行)
  - [5. 注册为系统服务（开机自启）](#5-注册为系统服务开机自启)
  - [6. 开放防火墙端口](#6-开放防火墙端口)
  - [7. 配置 HTTPS（强烈推荐）](#7-配置-https强烈推荐)
  - [8. 日常维护](#8-日常维护)
- [命令行参数](#命令行参数)
- [HTTP 接口](#http-接口)
- [安全说明](#安全说明)
- [开发与测试](#开发与测试)
- [项目结构](#项目结构)

## 功能

**文件管理**
- 上传单个或多个文件、整个文件夹，支持拖拽到页面上传，保留原来的目录结构
- 在网页上按 **Ctrl+V** 粘贴截图或复制的文件即可上传；截图会自动按时间命名，上传前可以预览和改名
- 新建文件夹、重命名、删除；多选（复选框，Shift 连选，Ctrl+A 全选）后可以批量下载或批量删除
- 下载文件支持断点续传；下载文件夹或多选的项目时，服务端边打包边输出 zip，不占用临时空间
- 每一项都能"复制路径"，复制的是服务器上的绝对路径，方便在服务器上用脚本或 AI 助手直接读取

**浏览与预览**
- 列表和网格两种视图；图片显示缩略图，由服务端生成并缓存，能按 EXIF 自动纠正照片方向
- 点击图片在当前页面全屏查看，可以用 ‹ ›、键盘 ← →、手机左右滑动切换图片
- 文本、代码、PDF、音视频可以直接在浏览器里预览

**交互体验**
- 右键菜单，以及每行的「⋯」菜单
- 所有确认和输入都用页面内的对话框；新建和重命名时实时校验名称；同名文件覆盖前会先确认
- 上传有进度条，显示速度和剩余时间，可以中途取消
- 支持深色模式，手机上也能正常使用

**安全**
- 账号密码登录，密码用 PBKDF2-SHA256 哈希保存；同一 IP 连续输错 5 次密码锁定 15 分钟
- 文件访问全部经过 Go 的 `os.Root`，可以阻止 `../` 和符号链接逃出存储目录
- 防 CSRF；预览文本和 SVG 时会隔离运行，上传的 HTML 页面不会执行脚本

## 截图

| 网格视图 | 右键菜单 |
|---|---|
| ![网格视图](docs/screenshots/grid.png) | ![右键菜单](docs/screenshots/context-menu.png) |
| **删除确认** | **Ctrl+V 粘贴上传** |
| ![删除确认](docs/screenshots/delete-dialog.png) | ![粘贴上传](docs/screenshots/paste.png) |
| **深色模式** | **手机** |
| ![深色模式](docs/screenshots/dark.png) | <img src="docs/screenshots/mobile.png" width="260" alt="手机"> |

## 快速开始

需要 Go 1.25 或更高版本。

```bash
git clone https://github.com/yooer/fileShare.git
cd fileShare
go build -o share .
./share passwd          # 设置用户名和密码，保存到 auth.json
./share                 # 默认监听 8090 端口，文件存放在 ./data
```

浏览器打开 `http://服务器IP:8090`，登录后就能使用。要长期运行，请继续看下面的部署教程。

## 部署教程

下面以 **Ubuntu / Debian** 为例，其他 Linux 发行版的步骤基本相同。整个过程大约需要 10 分钟。

### 1. 准备服务器

- 一台 Linux 服务器（云服务器或家里的机器都可以），64 位 x86 或 ARM 架构
- 内存建议 1GB 以上（生成超大图片的缩略图时比较占内存），磁盘空间取决于你要存多少文件
- 用一个**普通用户**登录（不建议用 root 运行服务），下面以用户 `ubuntu` 为例

### 2. 安装 Go 并编译

Go 只在编译时需要，编译出来的 `share` 是独立的可执行文件，运行时不需要 Go。

**方式 A：直接在服务器上编译（推荐）**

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

**方式 B：在自己电脑上交叉编译，再上传**

```bash
GOOS=linux GOARCH=amd64 go build -o share .     # ARM 服务器用 GOARCH=arm64
ssh ubuntu@服务器IP 'mkdir -p ~/fileShare'
scp share ubuntu@服务器IP:~/fileShare/
scp deploy/share.service ubuntu@服务器IP:~/fileShare/
```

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

看到 `share 已启动: 监听 :8090 ...` 说明启动成功。在浏览器打开 `http://服务器IP:8090` 测试登录和上传，确认没问题后按 `Ctrl+C` 停止，接着注册为服务。

> 如果浏览器打不开，多半是防火墙没放行，先看第 6 步。

### 5. 注册为系统服务（开机自启）

用 systemd **用户服务**运行，不需要 root 权限，程序崩溃后会自动重启。

```bash
mkdir -p ~/.config/systemd/user
cp ~/fileShare/deploy/share.service ~/.config/systemd/user/
# 如果代码不在 ~/fileShare，先编辑这个文件里的 WorkingDirectory 和 ExecStart 两处路径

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

> 如果按第 7 步配置了 HTTPS 反向代理，就**不要**对外开放 8090，只开放 80 和 443。

### 7. 配置 HTTPS（强烈推荐）

直接用 HTTP 访问时，密码和文件都是明文传输。如果你有域名，建议在前面加一层反向代理来提供 HTTPS。先把域名解析到服务器 IP，然后任选下面一种方式。

**第一步：让 fileShare 只监听本机，并信任反向代理**

编辑 `~/.config/systemd/user/share.service`，把 `ExecStart` 改成：

```ini
ExecStart=%h/fileShare/share -addr 127.0.0.1:8090 -trust-proxy -root data -auth auth.json -max-upload 2GB
```

```bash
systemctl --user daemon-reload && systemctl --user restart share
sudo ufw delete allow 8090/tcp      # 8090 不再需要对外开放
```

> `-trust-proxy` 的作用：让程序从反向代理传来的 `X-Forwarded-For` 请求头里取用户的真实 IP。不开的话，所有请求看起来都来自 `127.0.0.1`，一个人连续输错密码就会把**所有人**都锁在外面。这个参数**必须**和 `-addr 127.0.0.1:端口` 一起用，否则别人可以伪造请求头。

**第二步，方式 A：Caddy（最简单，自动申请和续期证书）**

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

**第二步，方式 B：Nginx**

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

### 8. 日常维护

| 操作 | 命令 |
|---|---|
| 查看状态 | `systemctl --user status share` |
| 查看实时日志 | `journalctl --user -u share -f` |
| 重启 | `systemctl --user restart share` |
| 修改密码 | `cd ~/fileShare && ./share passwd && systemctl --user restart share`（所有已登录的设备都要重新登录） |
| 升级到新版本 | `cd ~/fileShare && git pull && go build -o share . && systemctl --user restart share` |
| 清理缩略图缓存 | `rm -rf ~/fileShare/cache`（会自动重新生成） |
| 备份 | 备份 `data/`（所有文件）和 `auth.json`（账号）即可；`cache/` 不用备份 |

## 命令行参数

```
./share [参数]                启动服务
./share passwd [-auth 文件]   设置账号密码
```

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-addr` | `:8090` | 监听地址。放在反向代理后面时用 `127.0.0.1:8090` |
| `-root` | `data` | 文件存储目录，不存在会自动创建 |
| `-auth` | `auth.json` | 账号配置文件 |
| `-cache` | `cache` | 缩略图缓存目录，不能放在存储目录里 |
| `-max-upload` | `2GB` | 单次上传请求的大小上限，也就是单个文件的大小上限（网页会自动把多个文件分批上传），可以写 `500MB`、`10GB` 等 |
| `-session-ttl` | `168h` | 登录有效期，默认 7 天 |
| `-trust-proxy` | 关闭 | 部署在反向代理后面时开启，详见[第 7 步](#7-配置-https强烈推荐) |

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

## 安全说明

- **建议一定要配 HTTPS**（见部署教程第 7 步）。不配的话，登录密码和文件内容都是明文传输。
- 程序只有一个账号，适合个人或小团队使用，不支持多用户权限。
- 上传同名文件会**直接覆盖**（网页上会先确认）；删除**不能恢复**，重要文件请定期备份 `data/`。
- 预览文本和 SVG 时，响应会带 `Content-Security-Policy: sandbox`，HTML 只显示源码，所以上传的网页不能在本站里执行脚本。
- 登录 Cookie 是 `HttpOnly` + `SameSite=Lax`，HTTPS 下还会加上 `Secure`。修改密码后，所有旧的登录状态都会失效。

## 开发与测试

```bash
go vet . && go test .        # 单元测试：缩略图、EXIF、打包、批量删除、代理 IP 识别等
```

> 用 `go test .`，**不要**用 `go test ./...`。`./...` 会扫描 `data/` 目录，把用户上传的文件也当成代码，遇到中文目录名就会报错。

**前端端到端测试**：用 Playwright 驱动真实的 Chromium 浏览器，把登录、新建、重命名、右键菜单、多选下载和删除、网格视图、看图、覆盖确认、粘贴上传、取消上传等功能都实际操作一遍，共 38 项检查，并生成截图。

```bash
python3 -m venv ~/tools/pwvenv
~/tools/pwvenv/bin/pip install playwright
~/tools/pwvenv/bin/python -m playwright install --with-deps chromium

SHARE_DIR=$PWD bash e2e/run.sh          # 截图保存在 ~/share-e2e-shots/
```

脚本会用临时账号、临时数据和 18090 端口另外启动一个实例，不会影响正在运行的服务。

## 项目结构

```
├── main.go            启动入口、命令行参数
├── server.go          路由、登录、鉴权、CSRF、日志
├── handlers.go        列目录、上传、下载、zip 打包、预览、新建、重命名、删除
├── thumb.go           缩略图生成：缩放、EXIF 方向、缓存
├── auth.go            账号密码（PBKDF2）、登录 Cookie 签名、登录失败限制、passwd 子命令
├── web/               网页界面（index.html、login.html），编译时打包进程序
├── deploy/            systemd 服务模板
├── e2e/               Playwright 端到端测试
├── docs/screenshots/  README 截图
└── *_test.go          单元测试
```

运行时会生成以下文件，都已加入 `.gitignore`：`share`（程序本身）、`data/`（上传的文件）、`auth.json`（账号）、`cache/`（缩略图缓存）。
