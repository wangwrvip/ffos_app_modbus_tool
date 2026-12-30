// app_test.mjs 是前端纯逻辑的 Node 测试（node --test ui/app_test.mjs）。
// 覆盖：配置字段随模式/传输动态显示的规则；从站定义构造校验。
import { test } from 'node:test';
import assert from 'node:assert';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const logic = require('./logic.js');

test('从站 + TCP 显示监听项与忽略 Unit ID，不显示串口与远端项', () => {
  assert.equal(logic.shouldShow('tcp-listen', 'slave', 'tcp'), true);
  assert.equal(logic.shouldShow('tcp-remote', 'slave', 'tcp'), false);
  assert.equal(logic.shouldShow('serial', 'slave', 'tcp'), false);
  assert.equal(logic.shouldShow('ignore-unit', 'slave', 'tcp'), true);
  assert.equal(logic.shouldShow('role-slave', 'slave', 'tcp'), true);
  assert.equal(logic.shouldShow('role-master', 'slave', 'tcp'), false);
});

test('从站 + RTU 串口显示串口项，不显示 TCP 监听/远端与忽略 Unit ID', () => {
  assert.equal(logic.shouldShow('serial', 'slave', 'rtu'), true);
  assert.equal(logic.shouldShow('tcp-listen', 'slave', 'rtu'), false);
  assert.equal(logic.shouldShow('tcp-remote', 'slave', 'rtu'), false);
  assert.equal(logic.shouldShow('ignore-unit', 'slave', 'rtu'), false);
});

test('从站 + ASCII 串口显示串口项，不显示 TCP 项', () => {
  assert.equal(logic.shouldShow('serial', 'slave', 'ascii'), true);
  assert.equal(logic.shouldShow('tcp-listen', 'slave', 'ascii'), false);
  assert.equal(logic.shouldShow('tcp-remote', 'slave', 'ascii'), false);
  assert.equal(logic.shouldShow('ignore-unit', 'slave', 'ascii'), false);
});

test('从站 + RTU over TCP 显示 TCP 监听与忽略 Unit ID，不显示串口与远端项', () => {
  assert.equal(logic.shouldShow('tcp-listen', 'slave', 'rtu_over_tcp'), true);
  assert.equal(logic.shouldShow('ignore-unit', 'slave', 'rtu_over_tcp'), true);
  assert.equal(logic.shouldShow('tcp-remote', 'slave', 'rtu_over_tcp'), false);
  assert.equal(logic.shouldShow('serial', 'slave', 'rtu_over_tcp'), false);
});

test('主站 + TCP/RTU over TCP/ASCII 显示远端项，不显示监听与串口项', () => {
  for (const tr of ['tcp', 'rtu_over_tcp', 'ascii']) {
    assert.equal(logic.shouldShow('tcp-remote', 'master', tr), true, tr);
    assert.equal(logic.shouldShow('tcp-listen', 'master', tr), false, tr);
    assert.equal(logic.shouldShow('serial', 'master', tr), false, tr);
    assert.equal(logic.shouldShow('ignore-unit', 'master', tr), false, tr);
    assert.equal(logic.shouldShow('role-master', 'master', tr), true, tr);
    assert.equal(logic.shouldShow('role-slave', 'master', tr), false, tr);
  }
});

test('主站 + RTU 串口显示串口项，不显示 TCP 项', () => {
  assert.equal(logic.shouldShow('serial', 'master', 'rtu'), true);
  assert.equal(logic.shouldShow('tcp-remote', 'master', 'rtu'), false);
  assert.equal(logic.shouldShow('tcp-listen', 'master', 'rtu'), false);
  assert.equal(logic.shouldShow('ignore-unit', 'master', 'rtu'), false);
});

test('未知 data-show 键默认显示（保持向后兼容）', () => {
  assert.equal(logic.shouldShow('unknown-key', 'slave', 'tcp'), true);
});
