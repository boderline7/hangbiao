# 航标 · OpenWrt / LibWrt 通用构建

本构建不依赖 Docker。每个架构都提供两种文件：

- `hangbiao-openwrt-<架构>.tar.gz`：OpenWrt 根目录覆盖包，内含航标程序、procd 启动脚本和新版 LuCI「服务 → 航标」入口。
- `hangbiao-linux-<架构>`：同一次编译出的独立二进制，适合自己写启动脚本或放到其他 Linux。
- `SHA256SUMS`：全部产物的 SHA-256 校验值。

## 架构怎么选

| 设备 | 下载 |
| --- | --- |
| x86_64 软路由、普通 64 位 x86 Linux | `hangbiao-openwrt-x86_64.tar.gz` |
| 32 位 x86 | `hangbiao-openwrt-x86_32.tar.gz` |
| NN6000 V2（LibWrt 25.12，qualcommax / ipq60xx）、其他 ARM64 / aarch64 设备 | `hangbiao-openwrt-arm64.tar.gz` |
| 32 位 ARMv7 路由器（常见 Cortex-A7 / A9） | `hangbiao-openwrt-armv7.tar.gz` |
| 较旧的 ARMv6 / ARMv5 路由器 | 分别选 `armv6` / `armv5` |

## 安装（根目录覆盖包）

以下命令用 root 在该设备上执行；把文件名替换成对应架构的文件：

```sh
tar -xzf hangbiao-openwrt-arm64.tar.gz -C /
/etc/init.d/hangbiao enable
/etc/init.d/hangbiao restart
```

随后刷新 LuCI 页面并重新登录，在顶部菜单的 **服务 → 航标** 打开完整管理界面。也可以直接访问 `http://路由器IP:8630/`。

如果固件是 LibWrt 25.12 / OpenWrt 24.10 一类的新版 LuCI，会使用下面这些文件提供菜单和入口：

- `/usr/share/luci/menu.d/luci-app-hangbiao.json`
- `/usr/share/rpcd/acl.d/luci-app-hangbiao.json`
- `/www/luci-static/resources/view/hangbiao/index.js`

旧版仅 Lua 的 LuCI 不会显示这个新版菜单入口，但航标程序、启动脚本和 8630 独立页面仍可正常使用。

## 运行与排障

- 服务由 procd 管理：`/etc/init.d/hangbiao start|stop|restart|enable|disable`。
- 配置、节点和规则缓存都在 `/etc/hangbiao/`，重启与系统升级时请保留；备份复制整个目录。
- 查看日志：`logread -f | grep -i hangbiao`。
- HTTPS 拉取规则或订阅需要系统 CA 证书；若缺少请安装 `ca-bundle`（使用 apk 或 opkg 的固件按各自命令）。
- 服务端默认监听所有网卡的 `8630` 端口；LuCI 入口通过访问 LuCI 时的主机名打开对应地址。
- 此包是跨固件的通用文件包，不修改固件、内核、docker 或现有 OpenClash/Lucky/MosDNS 配置。

## 卸载

```sh
/etc/init.d/hangbiao stop
/etc/init.d/hangbiao disable
rm -f /usr/bin/hangbiao /etc/init.d/hangbiao \
  /usr/share/luci/menu.d/luci-app-hangbiao.json \
  /usr/share/rpcd/acl.d/luci-app-hangbiao.json \
  /www/luci-static/resources/view/hangbiao/index.js
rmdir /www/luci-static/resources/view/hangbiao 2>/dev/null || true
```

配置与规则缓存 `/etc/hangbiao/` 不会自动删除，确认不需要备份后自行移除。
