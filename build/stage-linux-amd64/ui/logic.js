// logic.js 提供前端可测试的纯逻辑函数，由 ui/app.js 通过全局对象使用，
// 也可被 node --test 直接 require（见 ui/app_test.mjs）。
// 仅包含确定性判断（哪些配置字段在某个模式/传输下显示），不涉及 DOM 与请求。

(function (global) {
  'use strict';

  // shouldShow 判断配置字段分组在给定模式/传输下是否显示。
  // 参数：key —— data-show 属性值（role-slave/role-master/tcp-listen/tcp-remote/serial/ignore-unit）
  //       mode —— "slave" | "master"
  //       transport —— "tcp" | "rtu" | "rtu_over_tcp" | "ascii"
  // 返回：true 表示显示该字段，false 表示隐藏
  function shouldShow(key, mode, transport) {
    var tcpLike = transport === 'tcp' || transport === 'rtu_over_tcp';
    switch (key) {
      case 'role-slave': return mode === 'slave';
      case 'role-master': return mode === 'master';
      case 'tcp-listen': return mode === 'slave' && tcpLike;
      case 'tcp-remote': return mode === 'master' && (tcpLike || transport === 'ascii');
      case 'serial': return (mode === 'slave' && (transport === 'rtu' || transport === 'ascii')) ||
        (mode === 'master' && transport === 'rtu');
      case 'ignore-unit': return mode === 'slave' && tcpLike;
      default: return true;
    }
  }

  var ModbusLogic = { shouldShow: shouldShow };
  if (typeof module !== 'undefined' && module.exports) {
    module.exports = ModbusLogic;
  }
  if (global) {
    global.ModbusLogic = ModbusLogic;
  }
})(typeof globalThis !== 'undefined' ? globalThis : this);
