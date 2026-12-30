(function () {
  'use strict';

  var APP_ID = 'com.ffos.modbustool';
  // 当前选中的数据表区域：coils | discrete | holding | input
  var currentArea = 'coils';
  var pollState = { polling: false };
  // 当前查看数据表的从站 Unit ID（缺省为配置的第一个从站）
  var selectedUnit = 1;
  // 最近一次从服务端读取/保存的配置（保留数据表容量与从站定义）
  var loadedConfig = null;

  // Host Bridge：所有消息使用顶层字段（type/v/appId + 消息专有字段）。
  function hostSend(type, fields) {
    if (!window.parent || window.parent === window) {
      return;
    }
    var msg = { type: type, v: 1, appId: APP_ID };
    if (fields) {
      Object.keys(fields).forEach(function (key) { msg[key] = fields[key]; });
    }
    window.parent.postMessage(msg, '*');
  }

  // 以相对路径请求应用自身 API（适配 /apps/<id>/ 子路径）；失败时抛带状态码的错误。
  function api(method, path, body) {
    var opts = { method: method, credentials: 'same-origin', headers: {} };
    if (body !== undefined && body !== null) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    return fetch(path, opts).then(function (resp) {
      return resp.json().catch(function () { return {}; }).then(function (data) {
        if (!resp.ok) {
          var msg = data && data.error ? data.error.message : ('HTTP ' + resp.status);
          var err = new Error(msg);
          err.status = resp.status;
          err.code = data && data.error ? data.error.code : '';
          throw err;
        }
        return data;
      });
    });
  }

  function $(id) { return document.getElementById(id); }
  function show(el, value) {
    if (!el) { return; }
    el.textContent = typeof value === 'string' ? value : JSON.stringify(value, null, 2);
  }
  function showError(el, err) {
    if (!el) { return; }
    el.textContent = '错误：' + (err && err.message ? err.message : String(err));
    el.className = 'out error-text';
  }
  function setConnBadge(state, text) {
    var el = $('conn-status');
    if (!el) { return; }
    el.className = 'badge ' + (state === 'ok' ? 'badge-running' : state === 'err' ? 'badge-error' : 'badge-idle');
    el.textContent = text;
  }

  // 按当前模式与传输方式动态显示配置字段（显示规则在 ui/logic.js，可被 Node 测试）。
  function updateFormVisibility() {
    var mode = $('cfg-mode').value;
    var transport = $('cfg-transport').value;
    document.querySelectorAll('[data-show]').forEach(function (el) {
      var key = el.getAttribute('data-show');
      if (ModbusLogic.shouldShow(key, mode, transport)) {
        el.classList.remove('hidden');
      } else {
        el.classList.add('hidden');
      }
    });
  }

  // 配置：读取与填写表单
  function fillConfig(c) {
    $('cfg-mode').value = c.mode || 'slave';
    $('cfg-transport').value = c.transport || 'tcp';
    $('cfg-unit').value = c.unitId || 1;
    $('cfg-listen').value = c.tcp && c.tcp.listenAddr ? c.tcp.listenAddr : '127.0.0.1';
    $('cfg-port').value = c.tcp && c.tcp.port ? c.tcp.port : 1502;
    $('cfg-remote').value = c.tcp && c.tcp.remoteAddr ? c.tcp.remoteAddr : '127.0.0.1';
    $('cfg-remote-port').value = c.tcp && c.tcp.remotePort ? c.tcp.remotePort : 502;
    $('cfg-serial-device').value = c.serial && c.serial.device ? c.serial.device : '';
    $('cfg-baud').value = String(c.serial && c.serial.baud ? c.serial.baud : 9600);
    $('cfg-parity').value = c.serial && c.serial.parity ? c.serial.parity : 'N';
    $('cfg-stopbits').value = String(c.serial && c.serial.stopBits ? c.serial.stopBits : 1);
    $('cfg-clear-on-start').checked = !!(c.datastore && c.datastore.clearOnStart);
    $('cfg-ignore-unit').checked = !!c.ignoreUnitId;
    $('master-interval').value = c.poll && c.poll.intervalMs ? c.poll.intervalMs : 1000;
    updateFormVisibility();
  }

  function readConfig() {
    var c = {
      mode: $('cfg-mode').value,
      transport: $('cfg-transport').value,
      tcp: {
        listenAddr: $('cfg-listen').value.trim(),
        port: parseInt($('cfg-port').value, 10) || 0,
        remoteAddr: $('cfg-remote').value.trim(),
        remotePort: parseInt($('cfg-remote-port').value, 10) || 0
      },
      serial: {
        device: $('cfg-serial-device').value.trim(),
        baud: parseInt($('cfg-baud').value, 10) || 9600,
        dataBits: 8,
        parity: $('cfg-parity').value,
        stopBits: parseInt($('cfg-stopbits').value, 10) || 1
      },
      unitId: parseInt($('cfg-unit').value, 10) || 1,
      slaves: (loadedConfig && loadedConfig.slaves) ? loadedConfig.slaves : [],
      ignoreUnitId: $('cfg-ignore-unit').checked,
      datastore: (loadedConfig && loadedConfig.datastore) ? loadedConfig.datastore : {
        coilsSize: 1000, discreteSize: 1000, holdingSize: 1000, inputSize: 1000,
        autoClear: false, clearOnStart: $('cfg-clear-on-start').checked
      },
      poll: {
        enabled: pollState.polling,
        intervalMs: parseInt($('master-interval').value, 10) || 1000
      }
    };
    // 从站定义列表为空时按旧单从站兼容生成默认从站
    if (!c.slaves || c.slaves.length === 0) {
      c.slaves = [{ unitId: c.unitId, datastore: c.datastore }];
    }
    // 同步默认从站的首项配置（clearOnStart 以页面勾选为准）
    var clearOnStart = $('cfg-clear-on-start').checked;
    c.datastore.clearOnStart = clearOnStart;
    c.slaves = c.slaves.map(function (s, i) {
      if (i === 0) {
        var ds = Object.assign({}, s.datastore || c.datastore);
        ds.clearOnStart = clearOnStart;
        return { unitId: s.unitId, datastore: ds };
      }
      return s;
    });
    return c;
  }

  function loadConfig() {
    return api('GET', 'api/config').then(function (c) {
      loadedConfig = c;
      fillConfig(c);
      // 选中从站缺省为配置的第一个从站
      if (c.slaves && c.slaves.length > 0) {
        if (!c.slaves.some(function (s) { return s.unitId === selectedUnit; })) {
          selectedUnit = c.slaves[0].unitId;
        }
      }
      renderSlaves();
      updateDatastoreLabel();
    }).catch(function (err) {
      showError($('slave-status-out'), err);
    });
  }

  function saveConfig() {
    var c = readConfig();
    return api('PUT', 'api/config', c).then(function (saved) {
      loadedConfig = saved;
      fillConfig(saved);
      renderSlaves();
      updateDatastoreLabel();
      return saved;
    });
  }

  // 从站列表：显示、添加、删除、选中查看
  function renderSlaves() {
    var body = $('slaves-body');
    if (!body) { return; }
    var slaves = (loadedConfig && loadedConfig.slaves) ? loadedConfig.slaves : [];
    if (slaves.length === 0) {
      body.innerHTML = '<tr><td colspan="6">暂无从站定义</td></tr>';
      return;
    }
    body.innerHTML = slaves.map(function (s) {
      var ds = s.datastore || {};
      var active = s.unitId === selectedUnit;
      return '<tr' + (active ? ' class="row-active"' : '') + '>' +
        '<td>' + s.unitId + '</td>' +
        '<td>' + (ds.coilsSize || 0) + '</td>' +
        '<td>' + (ds.discreteSize || 0) + '</td>' +
        '<td>' + (ds.holdingSize || 0) + '</td>' +
        '<td>' + (ds.inputSize || 0) + '</td>' +
        '<td><button data-view-unit="' + s.unitId + '" class="secondary">查看</button> ' +
        (slaves.length > 1 ? '<button data-del-unit="' + s.unitId + '" class="danger">删除</button>' : '') +
        '</td></tr>';
    }).join('');
    body.querySelectorAll('[data-view-unit]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        selectedUnit = parseInt(btn.getAttribute('data-view-unit'), 10);
        renderSlaves();
        updateDatastoreLabel();
        refreshDatastore();
      });
    });
    body.querySelectorAll('[data-del-unit]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var unit = parseInt(btn.getAttribute('data-del-unit'), 10);
        removeSlave(unit);
      });
    });
  }

  function addSlave() {
    var unit = parseInt($('new-slave-unit').value, 10);
    if (!unit || unit < 1 || unit > 247) {
      showError($('slave-status-out'), new Error('Unit ID 需在 1..247 之间'));
      return;
    }
    var defs = (loadedConfig && loadedConfig.slaves) ? loadedConfig.slaves.slice() : [];
    if (defs.some(function (s) { return s.unitId === unit; })) {
      showError($('slave-status-out'), new Error('Unit ID ' + unit + ' 已存在'));
      return;
    }
    if (defs.length >= 64) {
      showError($('slave-status-out'), new Error('从站数量已达上限 64'));
      return;
    }
    defs.push({
      unitId: unit,
      datastore: {
        coilsSize: parseInt($('new-slave-coils').value, 10) || 1000,
        discreteSize: parseInt($('new-slave-discrete').value, 10) || 1000,
        holdingSize: parseInt($('new-slave-holding').value, 10) || 1000,
        inputSize: parseInt($('new-slave-input').value, 10) || 1000,
        clearOnStart: false
      }
    });
    loadedConfig.slaves = defs;
    saveConfig().then(function () {
      selectedUnit = unit;
      renderSlaves();
      updateDatastoreLabel();
      refreshDatastore();
    }).catch(function (err) { showError($('slave-status-out'), err); });
  }

  function removeSlave(unit) {
    var defs = (loadedConfig && loadedConfig.slaves) ? loadedConfig.slaves.slice() : [];
    if (defs.length <= 1) {
      showError($('slave-status-out'), new Error('至少保留一个从站定义'));
      return;
    }
    loadedConfig.slaves = defs.filter(function (s) { return s.unitId !== unit; });
    if (selectedUnit === unit) {
      selectedUnit = loadedConfig.slaves[0].unitId;
    }
    saveConfig().then(function () {
      renderSlaves();
      updateDatastoreLabel();
      refreshDatastore();
    }).catch(function (err) { showError($('slave-status-out'), err); });
  }

  function updateDatastoreLabel() {
    var label = $('ds-slave-label');
    if (label) {
      label.textContent = '（从站 ID: ' + selectedUnit + '）';
    }
  }

  // 从站控制：启动、停止与状态
  function refreshSlaveStatus() {
    return api('GET', 'api/slave/status').then(function (st) {
      show($('slave-status-out'), st);
      setConnBadge(st.running ? 'ok' : 'idle', st.running ? '从站运行中' : '从站已停止');
      return st;
    }).catch(function (err) { showError($('slave-status-out'), err); });
  }

  function startSlave() {
    return saveConfig().then(function () {
      return api('POST', 'api/slave/start');
    }).then(function (st) {
      show($('slave-status-out'), st);
      setConnBadge('ok', '从站运行中');
      hostSend('ffos:notify', { text: '从站已启动' });
    }).catch(function (err) { showError($('slave-status-out'), err); setConnBadge('err', '启动失败'); });
  }

  function stopSlave() {
    return api('POST', 'api/slave/stop').then(function (st) {
      show($('slave-status-out'), st);
      setConnBadge('idle', '从站已停止');
    }).catch(function (err) { showError($('slave-status-out'), err); });
  }

  // 主站读写与轮询
  function parseValueList(raw) {
    return raw.split(/[,\s]+/).map(function (s) { return s.trim(); }).filter(function (s) { return s !== ''; });
  }
  function parseNumber(raw) {
    var s = raw.trim();
    if (s.indexOf('0x') === 0 || s.indexOf('0X') === 0) {
      return parseInt(s, 16);
    }
    return parseInt(s, 10);
  }

  function doMasterRead() {
    var fn = parseInt($('master-fn').value, 10);
    var req = {
      function: fn,
      address: parseInt($('master-addr').value, 10) || 0,
      quantity: parseInt($('master-qty').value, 10) || 1
    };
    return api('POST', 'api/master/read', req).then(function (resp) {
      show($('master-out'), resp);
      setConnBadge(resp.exception ? 'err' : 'ok', resp.exception ? ('异常 ' + resp.exceptionCode) : '通讯正常');
    }).catch(function (err) { showError($('master-out'), err); setConnBadge('err', '通讯失败'); });
  }

  function doMasterWrite() {
    var fn = parseInt($('master-fn').value, 10);
    var raw = $('master-value').value;
    var req = {
      function: fn,
      address: parseInt($('master-addr').value, 10) || 0
    };
    if (fn === 5) {
      req.valueBool = parseNumber(raw) !== 0;
    } else if (fn === 6) {
      req.value = parseNumber(raw);
    } else if (fn === 15) {
      req.values = parseValueList(raw).map(function (s) { return parseNumber(s) !== 0; });
    } else if (fn === 16) {
      req.values = parseValueList(raw).map(parseNumber);
    }
    return api('POST', 'api/master/write', req).then(function (resp) {
      show($('master-out'), resp);
      setConnBadge(resp.exception ? 'err' : 'ok', resp.exception ? ('异常 ' + resp.exceptionCode) : '写入成功');
    }).catch(function (err) { showError($('master-out'), err); setConnBadge('err', '通讯失败'); });
  }

  function startPoll() {
    var fn = parseInt($('master-fn').value, 10);
    return api('POST', 'api/master/poll/start', {
      function: fn,
      address: parseInt($('master-addr').value, 10) || 0,
      quantity: parseInt($('master-qty').value, 10) || 1,
      intervalMs: parseInt($('master-interval').value, 10) || 1000
    }).then(function (resp) {
      pollState.polling = true;
      show($('master-out'), resp);
    }).catch(function (err) { showError($('master-out'), err); });
  }

  function stopPoll() {
    return api('POST', 'api/master/poll/stop').then(function (resp) {
      pollState.polling = false;
      show($('master-out'), resp);
    }).catch(function (err) { showError($('master-out'), err); });
  }

  function refreshMasterStatus() {
    return api('GET', 'api/master/status').then(function (st) {
      pollState.polling = !!st.polling;
      return st;
    }).catch(function () { /* 忽略 */ });
  }

  // 数据表：渲染、编辑与清空（按当前选中的从站 Unit ID）
  function renderDatastore(snap) {
    var wrap = $('ds-table-wrap');
    if (!wrap || !snap) { return; }
    var start = parseInt($('ds-start').value, 10) || 0;
    var count = parseInt($('ds-count').value, 10) || 32;
    var arr = snap[currentArea] || [];
    var isBit = currentArea === 'coils' || currentArea === 'discrete';
    var html = '<table><thead><tr><th>地址</th><th>值</th><th>操作</th></tr></thead><tbody>';
    for (var i = 0; i < count; i++) {
      var addr = start + i;
      if (addr >= arr.length) { break; }
      var v = arr[addr];
      if (isBit) {
        html += '<tr><td>' + addr + '</td><td class="' + (v ? 'ds-cell-true' : 'ds-cell-false') + '">' + (v ? '1' : '0') + '</td>' +
          '<td><button data-set-bit="' + addr + '" data-cur="' + (v ? '1' : '0') + '" class="secondary">切换</button></td></tr>';
      } else {
        html += '<tr><td>' + addr + '</td><td><input data-reg="' + addr + '" type="number" min="0" max="65535" value="' + v + '"></td>' +
          '<td><button data-set-reg="' + addr + '" class="secondary">写入</button></td></tr>';
      }
    }
    html += '</tbody></table>';
    wrap.innerHTML = html;
    wrap.querySelectorAll('[data-set-bit]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var addr = parseInt(btn.getAttribute('data-set-bit'), 10);
        var cur = btn.getAttribute('data-cur') === '1';
        api('PUT', 'api/datastore/cell', {
          unit: selectedUnit, area: currentArea, address: addr, values: [!cur]
        }).then(function (s) { renderDatastore(s); }).catch(function (err) {
          showError($('slave-status-out'), err);
        });
      });
    });
    wrap.querySelectorAll('[data-set-reg]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var addr = parseInt(btn.getAttribute('data-set-reg'), 10);
        var input = wrap.querySelector('[data-reg="' + addr + '"]');
        var value = parseInt(input.value, 10) || 0;
        api('PUT', 'api/datastore/cell', {
          unit: selectedUnit, area: currentArea, address: addr, values: [value]
        }).then(function (s) { renderDatastore(s); }).catch(function (err) {
          showError($('slave-status-out'), err);
        });
      });
    });
  }

  function refreshDatastore() {
    return api('GET', 'api/datastore?unit=' + selectedUnit).then(function (snap) {
      renderDatastore(snap);
      return snap;
    }).catch(function (err) { showError($('slave-status-out'), err); });
  }

  function clearArea() {
    return api('POST', 'api/datastore/clear', { unit: selectedUnit, area: currentArea }).then(function (snap) {
      renderDatastore(snap);
    }).catch(function (err) { showError($('slave-status-out'), err); });
  }

  // 通讯日志
  function refreshLogs() {
    return api('GET', 'api/logs?limit=200').then(function (data) {
      var body = $('logs-body');
      if (!body) { return; }
      var logs = data.logs || [];
      body.innerHTML = logs.map(function (e) {
        var t = e.time ? new Date(e.time).toLocaleTimeString() : '';
        var dir = e.direction === 'rx' ? '收' : '发';
        return '<tr><td>' + t + '</td><td>' + dir + '</td><td>' + (e.transport || '') + '</td><td>' +
          (e.unitId !== undefined ? e.unitId : '') + '</td><td>' +
          (e.function !== undefined ? '0x' + Number(e.function).toString(16).toUpperCase() : '') +
          '</td><td>' + escapeHTML(e.summary || '') + '</td></tr>';
      }).join('');
    }).catch(function () { /* 忽略 */ });
  }

  function escapeHTML(s) {
    return String(s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  // 事件绑定与初始化
  document.addEventListener('DOMContentLoaded', function () {
    $('btn-load-config').addEventListener('click', loadConfig);
    $('btn-save-config').addEventListener('click', function () {
      saveConfig().then(function () { hostSend('ffos:notify', { text: '配置已保存' }); })
        .catch(function (err) { showError($('slave-status-out'), err); });
    });
    $('cfg-mode').addEventListener('change', updateFormVisibility);
    $('cfg-transport').addEventListener('change', updateFormVisibility);
    $('btn-slave-start').addEventListener('click', startSlave);
    $('btn-slave-stop').addEventListener('click', stopSlave);
    $('btn-slave-status').addEventListener('click', refreshSlaveStatus);
    $('btn-slave-add').addEventListener('click', addSlave);
    $('btn-master-read').addEventListener('click', doMasterRead);
    $('btn-master-write').addEventListener('click', doMasterWrite);
    $('btn-poll-start').addEventListener('click', startPoll);
    $('btn-poll-stop').addEventListener('click', stopPoll);
    $('btn-ds-refresh').addEventListener('click', function () {
      refreshDatastore();
      renderSlaves();
    });
    $('btn-ds-clear').addEventListener('click', clearArea);
    $('btn-logs-refresh').addEventListener('click', refreshLogs);
    $('btn-logs-clear').addEventListener('click', function () {
      api('DELETE', 'api/logs').then(refreshLogs).catch(function () { /* 忽略 */ });
    });
    document.querySelectorAll('.tab[data-area]').forEach(function (tab) {
      tab.addEventListener('click', function () {
        document.querySelectorAll('.tab[data-area]').forEach(function (t) { t.classList.remove('active'); });
        tab.classList.add('active');
        currentArea = tab.getAttribute('data-area');
        refreshDatastore();
      });
    });

    hostSend('ffos:window.setTitle', { title: 'Modbus 调试工具' });
    hostSend('ffos:context', {});
    loadConfig().then(function () {
      refreshSlaveStatus();
      refreshMasterStatus();
      refreshDatastore();
      refreshLogs();
    });
  });
})();
