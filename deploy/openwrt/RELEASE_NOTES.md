# 航标 · OpenWrt / LibWrt 通用构建

本构建不依赖 Docker。每次发布同时提供**原生安装包**和**按架构拆分的文件包**。

## 一、原生安装包（推荐，一个文件自动识别 CPU）

这三个原生包都同时携带 `x86_64`、`x86_32`、`arm64` 三种架构的静态程序，安装时/运行时按设备 CPU 自动选择；不依赖 Docker、libc 或额外运行库。配置与规则缓存仍在 `/etc/hangbiao/`。

| 系统 | 下载 | 安装 |
| --- | --- | --- |
| LibWrt 25.12、OpenWrt 24.10+（apk v3） | `hangbiao_<版本>_noarch.apk` | `apk add --allow-untrusted /tmp/hangbiao_<版本>_noarch.apk` |
| 使用 opkg 的较旧 OpenWrt | `hangbiao_<版本>_all.ipk` | `opkg install /tmp/hangbiao_<版本>_all.ipk` |
| 任意上述 OpenWrt，想用单文件安装器 | `hangbiao-<版本>.run` | `sh hangbiao-<版本>.run` |

原生安装包安装后自动启用并启动服务、刷新 LuCI 菜单。`.run` 自动识别 x86_64、x86_32、ARM64，可用 `sh hangbiao-<版本>.run --uninstall` 卸载。`apk del luci-app-hangbiao` 或 `opkg remove luci-app-hangbiao` 可卸载对应包；三者都不会自动删除 `/etc/hangbiao/` 中的配置和规则缓存。

**NN6000 V2（LibWrt 25.12）请直接用 `.apk`**；没有包管理器或想手工检查每个文件的，可以继续用下面的按架构文件包。

## 二、按架构拆分的文件包

- `hangbiao-openwrt-<架构>.tar.gz`：只含一个架构的根目录覆盖包，体积最小，内含航标程序、procd 启动脚本和新版 LuCI「服务 → 航标」入口。
- `hangbiao-linux-<架构>`：同一次编译出的独立二进制，适合自己写启动脚本或放到其他 Linux。
- `SHA256SUMS`：全部产物的 SHA-256 校验值。

## 架构怎么选

| 设备 | 下载 |
| --- | --- |
| x86_64 软路由、普通 64 位 x86 Linux | `hangbiao-openwrt-x86_64.tar.gz` |
| 32 位 x86 | `hangbiao-openwrt-x86_32.tar.gz` |
| NN6000 V2（LibWrt 25.12，qualcommax / ipq60xx）、其他 ARM64 / aarch64 设备 | `hangbiao-openwrt-arm64.tar.gz` |

## 三、LuCI 原生管理页

安装后在 LuCI 顶部菜单打开 **服务 → 航标**，页面直接提供：

- 实时显示服务运行状态、PID、开机自启状态、当前端口和访问地址；
- **启动 / 停止 / 重启**按钮，以及独立的**开启 / 关闭开机自启**按钮；
- **打开航标管理界面**按钮，新窗口跳转到当前端口的完整管理页；
- **监听端口**输入框（1–65535）和「保存并应用」，保存到 `/etc/config/hangbiao` 后自动重启服务并更新跳转地址；
- 数据目录 `/etc/hangbiao` 的位置提示。

默认端口是 `8630`。修改端口后，客户端的订阅地址也要跟着改成新端口，例如 `http://路由器IP:新端口/sub?target=auto`。升级原生包或执行 `.run` 时会保留已经修改过的端口配置。

## 安装（根目录覆盖包）

以下命令用 root 在该设备上执行；把文件名替换成对应架构的文件：

```sh
tar -xzf hangbiao-openwrt-arm64.tar.gz -C /
/etc/init.d/hangbiao enable
/etc/init.d/hangbiao restart
```

随后刷新 LuCI 页面并重新登录，在顶部菜单的 **服务 → 航标** 打开原生管理页，可从那里启动服务或点「打开航标管理界面」进入完整页面。

如果固件是 LibWrt 25.12 / OpenWrt 24.10 一类的新版 LuCI，会使用下面这些文件提供菜单和入口：

- `/usr/share/luci/menu.d/luci-app-hangbiao.json`
- `/usr/share/rpcd/acl.d/luci-app-hangbiao.json`
- `/www/luci-static/resources/view/hangbiao/index.js`

旧版仅 Lua 的 LuCI 不会显示这个新版菜单入口，但航标程序、启动脚本和 8630 独立页面仍可正常使用。

## 运行与排障

- 服务由 procd 管理：`/etc/init.d/hangbiao start|stop|restart|enable|disable`。
- 监听端口保存在 `/etc/config/hangbiao` 的 `option port`，默认 `8630`；改坏成非法值时启动脚本会回退到 `8630`。
- 配置、节点和规则缓存都在 `/etc/hangbiao/`，重启与系统升级时请保留；备份复制整个目录。
- 查看日志：`logread -f | grep -i hangbiao`。
- HTTPS 拉取规则或订阅需要系统 CA 证书；若缺少请安装 `ca-bundle`（使用 apk 或 opkg 的固件按各自命令）。
- 服务端默认监听所有网卡的 `8630` 端口；LuCI 的跳转按钮使用你访问 LuCI 时的主机名和当前保存的端口。
- 此包是跨固件的通用文件包，不修改固件、内核、docker 或现有 OpenClash/Lucky/MosDNS 配置。

## 卸载

```sh
/etc/init.d/hangbiao stop
/etc/init.d/hangbiao disable
rm -rf /usr/lib/hangbiao
rm -f /usr/bin/hangbiao /etc/init.d/hangbiao /etc/config/hangbiao \
  /usr/share/luci/menu.d/luci-app-hangbiao.json \
  /usr/share/rpcd/acl.d/luci-app-hangbiao.json \
  /www/luci-static/resources/view/hangbiao/index.js
rmdir /www/luci-static/resources/view/hangbiao 2>/dev/null || true
```

配置与规则缓存 `/etc/hangbiao/` 不会自动删除，确认不需要备份后自行移除。
