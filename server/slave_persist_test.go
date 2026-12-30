package main

import (
	"net"
	"testing"
)

// TestSlaveWritePersistsDatastore 验证从站处理主站写请求后数据表被持久化到磁盘，
// 重启后能恢复（对应数据表持久化需求）。
func TestSlaveWritePersistsDatastore(t *testing.T) {
	dir := t.TempDir()
	app := NewApp(dir)
	port := freePort(t)
	cfg := DefaultConfig()
	cfg.Datastore.CoilsSize = 8
	cfg.Datastore.DiscreteSize = 8
	cfg.Datastore.HoldingSize = 8
	cfg.Datastore.InputSize = 8
	cfg.TCP.Port = port
	if err := SaveConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	slave := NewSlave(cfg, app.ds, NewLogBuffer(50))
	// 从站引擎的持久化回调：由 App 注入，写请求后落盘
	slave.setPersist(app.persistDatastoreQuiet)
	if err := slave.Start(); err != nil {
		t.Fatalf("slave start: %v", err)
	}
	defer slave.Stop()

	conn, err := net.Dial("tcp", "127.0.0.1:"+itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// 主站写保持寄存器 3 为 0xBEEF
	if _, err := conn.Write(BuildMBAPFrame(1, 1, BuildWriteSingleRegisterRequest(3, 0xBEEF))); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMBAPFrame(conn); err != nil {
		t.Fatalf("read write response: %v", err)
	}
	// 重启应用，检查数据表恢复
	app2 := NewApp(dir)
	got := app2.ds.ReadHoldingRegisters(3, 1)
	if len(got) != 1 || got[0] != 0xBEEF {
		t.Fatalf("restored holding[3] = %v, want [0xBEEF]", got)
	}
	_ = app2.Close()
}
