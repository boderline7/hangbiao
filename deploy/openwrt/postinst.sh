#!/bin/sh
# apk / opkg 安装或升级后的收尾：启用服务、清掉 LuCI 菜单缓存。
# 在构建环境里离线解包时没有 rc.common/procd，服务操作自动跳过。

if [ -x /etc/rc.common ] && [ -x /etc/init.d/hangbiao ]; then
	/etc/init.d/hangbiao enable >/dev/null 2>&1 || true
	/etc/init.d/hangbiao restart >/dev/null 2>&1 || /etc/init.d/hangbiao start >/dev/null 2>&1 || true
fi
# 从早期携带六架构的版本升级时，顺手清掉已停止支持的三个 ARM 旧文件。
rm -f /usr/lib/hangbiao/hangbiao-linux-armv7 /usr/lib/hangbiao/hangbiao-linux-armv6 /usr/lib/hangbiao/hangbiao-linux-armv5
rm -rf /tmp/luci-modulecache /tmp/luci-indexcache /tmp/luci-indexcache.* >/dev/null 2>&1 || true
if [ -x /etc/init.d/rpcd ]; then
	/etc/init.d/rpcd reload >/dev/null 2>&1 || /etc/init.d/rpcd restart >/dev/null 2>&1 || true
fi
exit 0
