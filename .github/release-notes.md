## 下载哪个文件

| 你的设备 | 下载 |
|---|---|
| 普通 Linux 服务器 / PC（x86_64） | `fileShare_*_linux_amd64.tar.gz` |
| ARM 服务器、树莓派 4/5（64 位系统） | `fileShare_*_linux_arm64.tar.gz` |
| 老款树莓派、32 位 ARM 系统 | `fileShare_*_linux_armv7.tar.gz` |
| Windows | `fileShare_*_windows_amd64.zip` |
| Intel Mac / M 系列 Mac | `fileShare_*_darwin_amd64.tar.gz` / `fileShare_*_darwin_arm64.tar.gz` |

不确定 Linux 是哪种架构，可以运行 `uname -m`：`x86_64` 选 amd64，`aarch64` 选 arm64，`armv7l` 选 armv7。

解压后运行 `./share passwd` 设置账号，再运行 `./share` 启动。完整的部署步骤见 [README](https://github.com/yooer/fileShare#部署教程)。

`SHA256SUMS` 用来校验下载是否完整：`sha256sum -c SHA256SUMS --ignore-missing`。

> Windows 和 macOS 版本没有在真机上测试过。这两个系统上没有 systemd，需要手动运行或自行配置开机启动。
