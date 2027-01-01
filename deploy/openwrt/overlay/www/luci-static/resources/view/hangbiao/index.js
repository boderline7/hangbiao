'use strict';
'require view';
'require poll';
'require ui';
'require uci';
'require rpc';

var callRcList = rpc.declare({
	object: 'rc',
	method: 'list',
	params: [ 'name' ],
	expect: { '': {} }
});

var callRcInit = rpc.declare({
	object: 'rc',
	method: 'init',
	params: [ 'name', 'action' ]
});

var callServiceList = rpc.declare({
	object: 'service',
	method: 'list',
	params: [ 'name' ],
	expect: { '': {} }
});

function routerHost() {
	var host = window.location.hostname || '192.168.1.1';
	if (host.indexOf(':') >= 0 && host.charAt(0) !== '[')
		host = '[' + host + ']';
	return host;
}

function serviceUrl(port) {
	return 'http://' + routerHost() + ':' + port + '/';
}

function notify(message, kind) {
	ui.addNotification(null, E('p', {}, message), kind || 'info');
}

return view.extend({
	load: function() {
		return Promise.all([
			L.resolveDefault(uci.load('hangbiao'), null),
			this.fetchStatus()
		]);
	},

	fetchStatus: function() {
		return Promise.all([
			L.resolveDefault(callRcList('hangbiao'), {}),
			L.resolveDefault(callServiceList('hangbiao'), {})
		]);
	},

	parseEnabled: function(rc) {
		if (!rc || typeof rc !== 'object')
			return false;
		if (typeof rc.enabled === 'boolean')
			return rc.enabled;
		for (var k in rc) {
			if (rc[k] && typeof rc[k] === 'object' && typeof rc[k].enabled === 'boolean')
				return rc[k].enabled;
		}
		return false;
	},

	parseRunning: function(services) {
		var svc = services && services.hangbiao;
		var instances = svc && svc.instances;
		if (!instances || typeof instances !== 'object')
			return { running: false, pid: null };
		for (var k in instances) {
			var inst = instances[k];
			if (inst && inst.running)
				return { running: true, pid: inst.pid || (inst['pid'] != null ? inst['pid'] : null) };
		}
		return { running: false, pid: null };
	},

	applyStatus: function(statusPair) {
		this.enabled = this.parseEnabled(statusPair[0]);
		var run = this.parseRunning(statusPair[1]);
		this.running = run.running;
		this.pid = run.pid;
		this.updateUI();
	},

	refreshStatus: function() {
		var self = this;
		return this.fetchStatus().then(function(pair) {
			self.applyStatus(pair);
		});
	},

	updateUI: function() {
		if (!this.el)
			return;
		var self = this;
		var disabled = self.readonly || self.busy;

		self.el.status.textContent = self.running
			? (self.pid ? ('运行中（PID ' + self.pid + '）') : '运行中')
			: '已停止';
		self.el.status.style.color = self.running ? 'var(--success-color-high, #2e7d32)' : 'var(--error-color-high, #d33b3b)';
		self.el.enabledState.textContent = self.enabled ? '已开启（开机自动启动）' : '未开启（重启后不会自动运行）';
		self.el.enabledState.style.color = self.enabled ? 'var(--success-color-high, #2e7d32)' : 'var(--text-color-medium, #777)';

		self.el.start.disabled = disabled || self.running;
		self.el.stop.disabled = disabled || !self.running;
		self.el.restart.disabled = disabled;
		self.el.toggleEnable.disabled = disabled;
		self.el.toggleEnable.className = 'btn cbi-button ' + (self.enabled ? 'cbi-button-negative' : 'cbi-button-positive');
		self.el.toggleEnable.textContent = self.enabled ? '关闭开机自启' : '开启开机自启';
		self.el.save.disabled = disabled;
		self.el.port.disabled = self.readonly || self.busy;

		var url = serviceUrl(self.savedPort);
		self.el.open.href = url;
		self.el.open.textContent = '打开航标管理界面';
		self.el.currentUrl.href = url;
		self.el.currentUrl.textContent = url;
	},

	handleAction: function(action, ev) {
		var self = this;
		var labels = { start: '启动', stop: '停止', restart: '重启' };
		if (self.readonly || self.busy)
			return Promise.resolve();
		self.busy = true;
		self.updateUI();
		return callRcInit('hangbiao', action).then(function(ret) {
			if (ret)
				throw new Error('返回码 ' + ret);
			return new Promise(function(resolve) { window.setTimeout(resolve, 700); });
		}).then(function() {
			return self.refreshStatus();
		}).then(function() {
			if (action === 'stop' || self.running)
				notify('航标服务已' + labels[action] + '。', 'info');
			else
				notify('已发出' + labels[action] + '命令，但服务仍未运行，请查看系统日志。', 'warning');
		}).catch(function(e) {
			notify('航标服务' + labels[action] + '失败：' + (e && e.message ? e.message : e), 'danger');
		}).then(function() {
			self.busy = false;
			self.updateUI();
		});
	},

	handleToggleEnable: function() {
		var self = this;
		var action = self.enabled ? 'disable' : 'enable';
		if (self.readonly || self.busy)
			return Promise.resolve();
		self.busy = true;
		self.updateUI();
		return callRcInit('hangbiao', action).then(function(ret) {
			if (ret)
				throw new Error('返回码 ' + ret);
			return self.refreshStatus();
		}).then(function() {
			notify(self.enabled ? '已开启开机自启。' : '已关闭开机自启；当前正在运行的服务不受影响。', 'info');
		}).catch(function(e) {
			notify('修改开机自启失败：' + (e && e.message ? e.message : e), 'danger');
		}).then(function() {
			self.busy = false;
			self.updateUI();
		});
	},

	handleSavePort: function() {
		var self = this;
		if (self.readonly || self.busy)
			return Promise.resolve();
		var raw = String(self.el.port.value || '').trim();
		var port = Number(raw);
		if (!/^[0-9]+$/.test(raw) || port < 1 || port > 65535) {
			notify('端口必须是 1 到 65535 之间的整数。', 'warning');
			return Promise.resolve();
		}
		if (port === self.savedPort) {
			notify('端口没有变化，当前已经是 ' + port + '。', 'info');
			return Promise.resolve();
		}
		self.busy = true;
		self.updateUI();
		uci.set('hangbiao', 'main', 'port', String(port));
		return uci.save().then(function() {
			return uci.apply();
		}).then(function() {
			// uci.apply 会触发 procd 重载；再显式重启一次，保证一定按新端口启动。
			return callRcInit('hangbiao', 'restart');
		}).then(function(ret) {
			if (ret)
				throw new Error('服务重启返回码 ' + ret);
			self.savedPort = port;
			self.el.newUrl.textContent = '保存后访问地址：' + serviceUrl(port);
			return new Promise(function(resolve) { window.setTimeout(resolve, 800); });
		}).then(function() {
			return self.refreshStatus();
		}).then(function() {
			if (self.running)
				notify('端口已改为 ' + port + '，航标服务已在新端口正常运行。', 'info');
			else
				notify('端口已保存为 ' + port + '，但服务没有运行。请检查端口是否被其他程序占用，再查看系统日志。', 'warning');
		}).catch(function(e) {
			notify('修改端口失败：' + (e && e.message ? e.message : e) + '。如果配置已写入，可点「重启」重试。', 'danger');
		}).then(function() {
			self.busy = false;
			self.updateUI();
		});
	},

	render: function(data) {
		var self = this;
		self.readonly = !L.hasViewPermission || !L.hasViewPermission();
		self.busy = false;
		self.enabled = self.parseEnabled(data[1][0]);
		var run = self.parseRunning(data[1][1]);
		self.running = run.running;
		self.pid = run.pid;

		var cfgPort = parseInt(uci.get('hangbiao', 'main', 'port') || '8630', 10);
		self.savedPort = (cfgPort >= 1 && cfgPort <= 65535) ? cfgPort : 8630;

		var status = E('span', { 'style': 'font-weight:600' }, '读取中…');
		var enabledState = E('span', {}, '读取中…');
		var currentUrl = E('a', { 'href': serviceUrl(self.savedPort), 'target': '_blank', 'rel': 'noopener noreferrer' }, serviceUrl(self.savedPort));
		var open = E('a', {
			'class': 'btn cbi-button cbi-button-action important',
			'href': serviceUrl(self.savedPort),
			'target': '_blank',
			'rel': 'noopener noreferrer'
		}, '打开航标管理界面');

		var start = E('button', { 'type': 'button', 'class': 'btn cbi-button cbi-button-positive', 'click': ui.createHandlerFn(self, 'handleAction', 'start') }, '启动');
		var stop = E('button', { 'type': 'button', 'class': 'btn cbi-button cbi-button-negative', 'click': ui.createHandlerFn(self, 'handleAction', 'stop') }, '停止');
		var restart = E('button', { 'type': 'button', 'class': 'btn cbi-button cbi-button-action', 'click': ui.createHandlerFn(self, 'handleAction', 'restart') }, '重启');
		var toggleEnable = E('button', { 'type': 'button', 'class': 'btn cbi-button', 'click': ui.createHandlerFn(self, 'handleToggleEnable') }, '');

		var port = E('input', {
			'type': 'number',
			'inputmode': 'numeric',
			'min': '1',
			'max': '65535',
			'step': '1',
			'class': 'cbi-input-text',
			'style': 'width:120px',
			'value': String(self.savedPort),
			'input': function() {
				var p = Number(port.value);
				self.el.newUrl.textContent = (p >= 1 && p <= 65535)
					? '保存后访问地址：' + serviceUrl(p)
					: '端口必须是 1 到 65535 之间的整数';
			}
		});
		var newUrl = E('span', { 'class': 'cbi-value-description', 'style': 'display:block;margin-top:4px' }, '保存并应用后会重启服务，新的访问地址也会显示在下面。');
		var save = E('button', { 'type': 'button', 'class': 'btn cbi-button cbi-button-apply important', 'click': ui.createHandlerFn(self, 'handleSavePort') }, '保存并应用');

		self.el = {
			status: status, enabledState: enabledState, currentUrl: currentUrl, open: open,
			start: start, stop: stop, restart: restart, toggleEnable: toggleEnable,
			port: port, newUrl: newUrl, save: save
		};

		var body = E('div', { 'class': 'cbi-map hangbiao-panel' }, [
			E('h2', {}, '航标'),
			E('div', { 'class': 'cbi-map-descr' }, '这里直接管理 OpenWrt 上的航标服务：启动、停止、开机自启、监听端口和跳转管理界面。'),

			E('div', { 'class': 'cbi-section' }, [
				E('h3', {}, '服务状态'),
				E('table', { 'class': 'table' }, [
					E('tr', { 'class': 'tr' }, [
						E('td', { 'class': 'th', 'style': 'width:180px' }, '运行状态'),
						E('td', { 'class': 'td' }, status)
					]),
					E('tr', { 'class': 'tr' }, [
						E('td', { 'class': 'th' }, '开机自启'),
						E('td', { 'class': 'td' }, enabledState)
					]),
					E('tr', { 'class': 'tr' }, [
						E('td', { 'class': 'th' }, '当前访问地址'),
						E('td', { 'class': 'td' }, currentUrl)
					]),
					E('tr', { 'class': 'tr' }, [
						E('td', { 'class': 'th' }, '数据目录'),
						E('td', { 'class': 'td' }, E('code', {}, '/etc/hangbiao'))
					])
				]),
				E('div', { 'style': 'display:flex;gap:8px;flex-wrap:wrap;margin-top:12px' }, [
					open, start, stop, restart, toggleEnable
				])
			]),

			E('div', { 'class': 'cbi-section' }, [
				E('h3', {}, '监听端口'),
				E('div', { 'class': 'cbi-value' }, [
					E('label', { 'class': 'cbi-value-title' }, '服务端口'),
					E('div', { 'class': 'cbi-value-field' }, [
						port,
						newUrl,
						E('div', { 'class': 'cbi-value-description' }, '默认 8630。改成其他程序没有占用的端口后，点「保存并应用」。订阅地址和管理界面的端口都要跟着改。')
					])
				]),
				E('div', { 'style': 'margin-top:8px' }, [ save ])
			]),

			E('div', { 'class': 'cbi-section' }, [
				E('h3', {}, '配置与规则'),
				E('p', {}, '节点订阅、分组、规则集、规则直接写进订阅、拉取加速代理等完整功能，请点「打开航标管理界面」。'),
				E('p', { 'class': 'cbi-value-description' }, '航标不依赖 Docker；配置和已取回的规则都保存在 /etc/hangbiao。升级或重刷固件前请备份这个目录。')
			])
		]);

		self.updateUI();
		poll.add(function() { return self.refreshStatus(); }, 3);
		return body;
	},

	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});
