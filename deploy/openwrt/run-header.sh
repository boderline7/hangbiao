#!/bin/sh
# 航标 OpenWrt 通用安装器 @VERSION@
# 用法：sh hangbiao-@VERSION@.run        安装/升级（自动识别 x86 或 ARM）
#       sh hangbiao-@VERSION@.run --uninstall  卸载程序与菜单，保留 /etc/hangbiao 数据

set -eu
VERSION='@VERSION@'

if [ "$(id -u)" != "0" ]; then
	echo "请用 root 运行：sh $0"
	exit 1
fi

clear_luci_cache() {
	rm -rf /tmp/luci-modulecache /tmp/luci-indexcache /tmp/luci-indexcache.* >/dev/null 2>&1 || true
	if [ -x /etc/init.d/rpcd ]; then
		/etc/init.d/rpcd reload >/dev/null 2>&1 || /etc/init.d/rpcd restart >/dev/null 2>&1 || true
	fi
}

if [ "${1:-}" = "--uninstall" ]; then
	if [ -x /etc/init.d/hangbiao ]; then
		/etc/init.d/hangbiao stop >/dev/null 2>&1 || true
		/etc/init.d/hangbiao disable >/dev/null 2>&1 || true
	fi
	rm -rf /usr/lib/hangbiao
	rm -f /usr/bin/hangbiao \
		/etc/init.d/hangbiao \
		/usr/share/luci/menu.d/luci-app-hangbiao.json \
		/usr/share/rpcd/acl.d/luci-app-hangbiao.json \
		/www/luci-static/resources/view/hangbiao/index.js
	rmdir /www/luci-static/resources/view/hangbiao >/dev/null 2>&1 || true
	clear_luci_cache
	echo "已卸载航标程序与 LuCI 菜单。配置和规则缓存仍在 /etc/hangbiao，如不需要请自行备份后删除。"
	exit 0
fi

if [ "${1:-}" = "--help" ] || [ "${1:-}" = "-h" ]; then
	echo "航标 OpenWrt 通用安装器 $VERSION"
	echo "  sh $0              安装或升级"
	echo "  sh $0 --uninstall  卸载（保留 /etc/hangbiao）"
	exit 0
fi

if [ ! -f /etc/rc.common ]; then
	echo "没有找到 /etc/rc.common，这个 .run 是给 OpenWrt / LibWrt 用的；其他 Linux 请下载独立的 hangbiao-linux-* 二进制。"
	exit 1
fi

case "$(uname -m)" in
	x86_64|amd64) CPU='64 位 x86' ;;
	i386|i486|i586|i686) CPU='32 位 x86' ;;
	aarch64|arm64) CPU='ARM64 / aarch64' ;;
	*)
		echo "暂不支持当前 CPU 架构：$(uname -m)（支持 x86_64、x86_32、arm64）"
		exit 1
		;;
esac

echo "正在安装航标 $VERSION（$CPU）…"
# 升级时保留用户已经改过的端口等配置，不让新包里的默认配置覆盖它。
CONFIG_BACKUP=''
if [ -f /etc/config/hangbiao ]; then
	CONFIG_BACKUP="$(mktemp /tmp/hangbiao-config.XXXXXX)"
	cp -p /etc/config/hangbiao "$CONFIG_BACKUP"
fi
PAYLOAD_LINE="$(awk '/^__HANGBIAO_PAYLOAD__$/ { print NR + 1; exit 0 }' "$0")"
if [ -z "$PAYLOAD_LINE" ]; then
	echo "安装包损坏：找不到内置数据起点。请重新下载。"
	exit 1
fi
tail -n +"$PAYLOAD_LINE" "$0" | tar -xz -C /
if [ -n "$CONFIG_BACKUP" ]; then
	cp -p "$CONFIG_BACKUP" /etc/config/hangbiao
	rm -f "$CONFIG_BACKUP"
fi
rm -f /usr/lib/hangbiao/hangbiao-linux-armv7 /usr/lib/hangbiao/hangbiao-linux-armv6 /usr/lib/hangbiao/hangbiao-linux-armv5
chmod 0755 /usr/bin/hangbiao /etc/init.d/hangbiao /usr/lib/hangbiao/hangbiao-linux-* 2>/dev/null || true

/etc/init.d/hangbiao enable >/dev/null 2>&1 || true
if /etc/init.d/hangbiao restart >/dev/null 2>&1; then
	clear_luci_cache
	IP="$(uci -q get network.lan.ipaddr 2>/dev/null || true)"
	[ -n "$IP" ] || IP='路由器IP'
	echo "安装完成，航标已启动。"
	echo "打开 LuCI：服务 → 航标，或访问 http://$IP:8630/"
	echo "配置与规则缓存保存在 /etc/hangbiao；卸载请运行：sh $0 --uninstall"
else
	echo "程序文件已安装，但服务启动失败。请运行 logread | grep -i hangbiao 查看原因。" >&2
	exit 1
fi
exit 0
__HANGBIAO_PAYLOAD__
