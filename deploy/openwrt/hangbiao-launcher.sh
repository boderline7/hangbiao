#!/bin/sh
# 通用安装包入口：按当前设备的 CPU 架构选择随包附带的静态二进制。
# 所有二进制都是同一次源码编译的，不依赖路由器上的 Docker 或额外运行库。

case "$(uname -m)" in
	x86_64|amd64)
		BIN=hangbiao-linux-x86_64
		;;
	i386|i486|i586|i686)
		BIN=hangbiao-linux-x86_32
		;;
	aarch64|arm64)
		BIN=hangbiao-linux-arm64
		;;
	armv7l|armv7|armv8l)
		BIN=hangbiao-linux-armv7
		;;
	armv6l|armv6)
		BIN=hangbiao-linux-armv6
		;;
	armv5tel|armv5l|armv5tejl|armv5)
		BIN=hangbiao-linux-armv5
		;;
	*)
		echo "hangbiao: unsupported CPU architecture: $(uname -m)" >&2
		exit 1
		;;
esac

exec "/usr/lib/hangbiao/$BIN" "$@"
