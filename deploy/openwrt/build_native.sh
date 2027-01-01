#!/usr/bin/env bash
# 将 x86_64、x86_32、arm64 三种原始二进制组装成 OpenWrt 通用原生软件包：
#   .apk  apk-tools v3（LibWrt 25.12 / OpenWrt 24.10+）
#   .ipk  opkg（较旧的 OpenWrt）
#   .run  自解压安装器（自动识别架构，适合直接 scp 到路由器执行）
#
# 用法：build_native.sh <apk可执行文件> <版本号> <输出目录> <输入目录>
# 输入目录应包含 hangbiao-linux-{x86_64,x86_32,arm64,armv7,armv6,armv5}。
set -euo pipefail

APK_BIN="${1:?需要 apk-tools v3 可执行文件}"
VERSION="${2:-0.1.0-r1}"
OUT="${3:-dist}"
IN="${4:-native-input}"
HERE="$(cd "$(dirname "$0")" && pwd)"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
IN="$(cd "$IN" && pwd)"

if ! "$APK_BIN" --version 2>/dev/null | grep -q 'apk-tools 3'; then
	echo "需要 apk-tools 3.x 才能生成 apk v3 包：$APK_BIN" >&2
	exit 1
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
ROOT="$TMP/root"
mkdir -p "$ROOT/usr/bin" "$ROOT/usr/lib/hangbiao"

SLUGS="x86_64 x86_32 arm64"
for slug in $SLUGS; do
	src="$IN/hangbiao-linux-$slug"
	[ -f "$src" ] || { echo "缺少架构产物：$src" >&2; exit 1; }
	install -m 0755 "$src" "$ROOT/usr/lib/hangbiao/hangbiao-linux-$slug"
done
install -m 0755 "$HERE/hangbiao-launcher.sh" "$ROOT/usr/bin/hangbiao"
cp -a "$HERE/overlay/." "$ROOT/"
chmod 0755 "$ROOT/etc/init.d/hangbiao"
# apk mkpkg 会把 uid/gid 映射为用户名；必须是 root:root 才能被 OpenWrt 安装。
chown -R 0:0 "$ROOT"

install -m 0755 "$HERE/postinst.sh" "$TMP/postinst"

# ---------- .ipk：ar(debian-binary + control.tar.gz + data.tar.gz) ----------
IPK_WORK="$TMP/ipk"
mkdir -p "$IPK_WORK/control"
printf '2.0\n' > "$IPK_WORK/debian-binary"
INSTALLED_KB="$(du -sk "$ROOT" | awk '{ print $1 }')"
cat > "$IPK_WORK/control/control" <<EOF
Package: luci-app-hangbiao
Version: $VERSION
Depends: libc
Section: luci
Priority: optional
Maintainer: boderline7 <https://github.com/boderline7>
Architecture: all
Installed-Size: $INSTALLED_KB
License: MIT
Description: Hangbiao proxy rule generator with LuCI entry and multi-arch launcher.
EOF
install -m 0755 "$HERE/postinst.sh" "$IPK_WORK/control/postinst"
printf '/etc/config/hangbiao\n' > "$IPK_WORK/control/conffiles"
tar --owner=0 --group=0 --numeric-owner -C "$IPK_WORK/control" -czf "$IPK_WORK/control.tar.gz" .
tar --owner=0 --group=0 --numeric-owner -C "$ROOT" -czf "$IPK_WORK/data.tar.gz" .
IPK_OUT="$OUT/hangbiao_${VERSION}_all.ipk"
rm -f "$IPK_OUT"
(cd "$IPK_WORK" && ar rc "$IPK_OUT" debian-binary control.tar.gz data.tar.gz)

# ---------- .apk：apk-tools v3 mkpkg 官方格式 ----------
# 静态二进制按运行架构自动选择，包本身与 CPU 无关，所以在 apk 里声明 noarch。
APK_OUT="$OUT/hangbiao_${VERSION}_noarch.apk"
rm -f "$APK_OUT"
"$APK_BIN" mkpkg \
	--compat 3.0.0_pre1 \
	--files "$ROOT" \
	--output "$APK_OUT" \
	--info "name:luci-app-hangbiao" \
	--info "version:$VERSION" \
	--info "arch:noarch" \
	--info "description:Hangbiao proxy rule generator with LuCI entry and multi-arch launcher" \
	--info "license:MIT" \
	--info "origin:hangbiao" \
	--info "maintainer:boderline7" \
	--info "url:https://github.com/boderline7/hangbiao" \
	--script "post-install:$TMP/postinst" \
	--script "post-upgrade:$TMP/postinst"

# ---------- .run：同一份 data.tar.gz 追加在自解压脚本后面 ----------
RUN_OUT="$OUT/hangbiao-${VERSION}.run"
sed "s/@VERSION@/$VERSION/g" "$HERE/run-header.sh" > "$RUN_OUT"
cat "$IPK_WORK/data.tar.gz" >> "$RUN_OUT"
chmod 0755 "$RUN_OUT"

echo "原生软件包已生成："
ls -lh "$APK_OUT" "$IPK_OUT" "$RUN_OUT"
