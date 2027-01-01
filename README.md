# 航标（hangbiao）

> 规则数据来源：[ACL4SSR/ACL4SSR](https://github.com/ACL4SSR/ACL4SSR)，按 commit 直连其仓库，不随本项目分发。
> 策略组交互参考：[pengchujin/tower](https://github.com/pengchujin/tower)（MIT），代码与界面独立重写。

Web 版代理配置生成器：Go 单二进制 + Docker，跑在 x86 / ARM 服务器上，生成 Clash(mihomo) 配置并对外提供订阅地址，也可导出 Shadowrocket（小火箭）与 PassWall 的订阅。

核心模型是**有序策略组**：组的位置就是规则优先级，最后补 `MATCH`。手工创建的方案直接按组顺序摊平规则；ACL4SSR 方案首次载入保留上游 ini 的原始规则顺序，拖动承载规则的组后会把规则按新的组顺序重排并保存，不用改模板，也不会被订阅刷新覆盖。

## 功能

- **订阅**：Clash YAML、Base64、明文 `ss / vmess / trojan / vless / hysteria2 / hysteria / tuic / anytls`，支持粘贴原文
- **分组**：拖拽排序，select / url-test / fallback / load-balance；成员支持 `$nodes` / `$groups` / `$regions` 占位，可隐藏
- **地区组**：按节点名国旗/关键字识别港、日、美、新、台、韩、英、德、法，自动生成选择组与隐藏的延迟优选组
- **规则**：13 种类型；规则集只在被引用时写入配置。默认仍让客户端按远程 URL 下载，也可打开下方的明文内置
- **规则直接写进订阅**：设置里的「规则直接写进订阅」默认关闭，打开后由航标自己取回并保存规则内容，把 `RULE-SET` 引用按原位置、原目标展开成实际 `rules`，订阅里不再输出 `rule-providers` 链接。支持 `classical / domain / ipcidr` 的明文与 YAML；`mrs` 压缩格式第一版明确提示不支持，不悄悄改回外链。内容保存在数据目录，更新失败继续使用上次成功版本；没有可用内容时生成订阅返回明确错误，不输出半份配置
- **mihomo 规则兼容**：生成 Clash/OpenClash 订阅时默认 `compat=mihomo`，按 mihomo 实际类型白名单过滤。ACL4SSR `ProxyMedia.list` 等规则集里的 Clash Premium 专有 `URL-REGEX` 会在输出层跳过（日志和导出提示包含规则集名、原始行号、原文），其它规则保持原顺序与目标组。内置模式直接过滤 `rules:`；非内置模式由航标提供过滤版 rule-provider 正文，原始缓存文件与 SHA-256 索引不改。需要原始规则的客户端可显式加 `compat=clash-premium`
- **拉取加速代理**：设置里可填 HTTP / HTTPS / SOCKS5（可带账号密码）代理。航标刷新机场订阅、取回规则内容、同步 ACL4SSR、拉取检测时优先走它，代理这次不通会自动回退原来的直连路径，并在界面标出最近一次成功实际经代理还是直连。只影响服务端拉取，不改变客户端节点；密码不进入日志和状态提示
- **方案**：内置三套，分组页「同步 ACL4SSR」可拉取全部 33 份 ini，无需重建镜像
- **导出**：Clash、Shadowrocket（小火箭，Clash YAML 去掉 mihomo 专属键）、PassWall
- **开关（TUN 默认关闭，其余默认全开）**：IPv6、TUN + 加密 DNS、Tailscale 直连、本地 IP / 微力同步 / 常见 BT 下载直连、仅代理常见端口
- **按客户端置灰**：设置页跟随当前导出目标，把该客户端不支持的项置灰并禁用（小火箭不读 TUN / 混合端口 / 允许局域网；PassWall 只保留配置名、更新间隔、节点筛选）
- **订阅刷新**：按间隔自动刷新（默认 24 小时）；到期判断看每个订阅的 `updatedAt`，容器/机器重启后不会漏刷也不会重复拉取，也可一键刷新
- **分组成员跟随**：订阅更新（自动或手动）之后，新增节点自动进入「收全了所有节点」的组与带筛选规则的组，已消失的节点自动移除，不用重新载入方案
- **节点筛选**：正则包含 / 不包含，对导出与分发统一生效

## 部署

```bash
docker run -d --name hangbiao \
  -p 8630:8630 \
  -v /opt/hangbiao:/data \
  --restart unless-stopped \
  ghcr.io/boderline7/hangbiao:latest
```

自动匹配 amd64 / arm64。

## 使用

1. **订阅** → 添加机场订阅
2. **分组** → 载入方案或新建组
3. 组内加站点或规则
4. 拖动调整组顺序（= 匹配优先级）
5. **导出** → 预览 → 复制订阅地址

需要让路由器等客户端不再自己下载规则时，到 **设置 → 规则直接写进订阅** 打开开关，等「规则集」页显示被引用的规则已全部准备好，再让客户端重新拉取订阅。航标自己拉订阅或规则不顺畅时，可在 **设置 → 拉取加速代理** 填写代理地址并点「测试加速代理」。

客户端填 `http://<服务器IP>:8630/sub?target=auto`，需要固定格式时换成 `clash` / `shadowrocket`（或 `sr`）/ `passwall`。auto 按 UA 识别，UA 含 `Shadowrocket` 或 `PassWall` 时自动套用对应格式。`compat` 默认 `mihomo`，显式 `&compat=clash-premium` 可获取不过滤 `URL-REGEX` 的原始规则；`/api/export` 同样支持该参数。

## OpenWrt / LibWrt（不需要 Docker）

每次推送 `main`，除了构建多架构 Docker 镜像，还会自动交叉编译 `x86_64`、`x86_32`、`arm64` 三种 Linux/OpenWrt 架构，附在 GitHub Releases 的 `openwrt-build-<运行序号>` 里：

- **原生包**：`hangbiao_<版本>_noarch.apk`（apk-tools v3，LibWrt 25.12）、`hangbiao_<版本>_all.ipk`（旧版 opkg）、`hangbiao-<版本>.run`（自解压安装器）。三者都携带上述三种架构的静态程序并自动识别 CPU，安装后自动启用 procd 服务并刷新 LuCI 菜单。
- `hangbiao-openwrt-<架构>.tar.gz`：只含单个架构的根目录覆盖包，体积更小。
- `hangbiao-linux-<架构>`：同次编译的独立二进制。
- `SHA256SUMS`：校验值。

NN6000 V2 的 [LibWrt 25.12 固件](https://github.com/msq880/nn6000-firmware)目标为 `qualcommax/ipq60xx`，系统用 `apk`。推荐下载 `hangbiao_<版本>_noarch.apk` 后执行 `apk add --allow-untrusted /tmp/hangbiao_<版本>_noarch.apk`。也可以下载较小的 `hangbiao-openwrt-arm64.tar.gz`，典型安装：

```sh
tar -xzf hangbiao-openwrt-arm64.tar.gz -C /
/etc/init.d/hangbiao enable
/etc/init.d/hangbiao restart
```

之后在 LuCI 的「服务 → 航标」进入原生管理页：可查看运行状态，直接启动、停止、重启，开关开机自启，修改监听端口并保存应用，也可点「打开航标管理界面」跳到完整页面。端口和说明见 [OpenWrt 发布说明](deploy/openwrt/RELEASE_NOTES.md)。配置与规则缓存都在 `/etc/hangbiao/`，升级固件时保留该目录即可；旧版纯 Lua LuCI 不显示新版菜单，但独立页面与启动脚本仍可使用。

## 数据

配置与订阅节点在 `/data/state.json`，ACL4SSR 方案同步缓存在 `/data/acl4ssr-sync.json`，已取回的规则集原文与索引在 `/data/ruleset/`。备份请复制整个 `/data`（至少保留前两者；把 `ruleset/` 一起备份，恢复后无需重新取回规则）。清除该目录只会让航标重新准备规则，不影响订阅与分组。

OpenWrt / LibWrt 直接运行时，对应数据位于 `/etc/hangbiao/`（`state.json`、`acl4ssr-sync.json`、`ruleset/`）。

## 许可

MIT，见 `LICENSE`。
