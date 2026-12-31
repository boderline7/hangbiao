'use strict';
'require view';
'require ui';

/*
 * 航标 LuCI 入口（LibWrt 25.12 / 新版 JavaScript LuCI）。
 *
 * 航标保留了完整的独立管理界面。这里不重写分组拖拽等复杂交互，而是在 LuCI
 * 的「服务 → 航标」里直接承载它；后端仍监听路由器的 8630 端口。
 * 用当前访问 LuCI 的主机名拼地址，路由器 IP 或主机名变化都不需要改文件。
 */
return view.extend({
	render: function() {
		var host = window.location.hostname || '192.168.1.1';
		if (host.indexOf(':') >= 0 && host.charAt(0) !== '[')
			host = '[' + host + ']';
		var url = 'http://' + host + ':8630/';
		var isPassive = L.hasViewPermission ? !L.hasViewPermission() : false;

		var body = E('div', { 'class': 'cbi-map hangbiao-embed' }, [
			E('h2', {}, '航标'),
			E('div', { 'class': 'cbi-map-descr' }, [
				'规则与策略组配置生成器。下方是航标完整管理界面；配置与规则缓存保存在路由器的 /etc/hangbiao，不依赖 Docker。',
				' ',
				E('a', {
					'href': url,
					'target': '_blank',
					'rel': 'noopener noreferrer'
				}, '在新窗口打开')
			]),
			E('iframe', {
				'src': url,
				'title': '航标',
				'class': 'hangbiao-frame',
				'allow': 'clipboard-read; clipboard-write',
				'loading': 'eager',
				'style': 'display:block;width:100%;height:calc(100vh - 185px);min-height:680px;border:1px solid var(--border-color-medium,#d8dde6);border-radius:10px;background:#fff;'
			}),
			isPassive ? E('p', { 'class': 'alert-message warning' }, '当前账号没有写入权限，只能查看；修改配置请使用管理员账号。') : ''
		]);

		return body;
	}
});
