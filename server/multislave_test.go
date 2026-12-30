package main

import (
	"net"
	"testing"
	"time"
)

// startMultiSlave 启动一个使用给定从站定义与端口的多从站 TCP 引擎，并返回引擎与地址。
func startMultiSlave(t *testing.T, defs []SlaveDef, ignoreUnitID bool) (*Slave, *DatastoreStore, string) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Mode = ModeSlave
	cfg.Transport = TransportTCP
	cfg.TCP.ListenAddr = "127.0.0.1"
	cfg.TCP.Port = 0
	cfg.TCP.Port = 0
	cfg.Slaves = defs
	cfg.IgnoreUnitID = ignoreUnitID
	store := NewDatastoreStore(defs)
	slave := NewSlaveStore(cfg, store, NewLogBuffer(100))
	if err := slave.Start(); err != nil {
		t.Fatalf("slave.Start error: %v", err)
	}
	t.Cleanup(func() { _ = slave.Stop() })
	return slave, store, slave.Addr()
}

// TestSlaveRoutesByUnitIDToOwnDatastore 验证同一 TCP 监听上不同 Unit ID 的请求读各自数据表。
func TestSlaveRoutesByUnitIDToOwnDatastore(t *testing.T) {
	defs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 2, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
	}
	_, store, addr := startMultiSlave(t, defs, false)
	_ = store.Get(1).WriteHoldingRegisters(0, []uint16{0x1111})
	_ = store.Get(2).WriteHoldingRegisters(0, []uint16{0x2222})

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// 单元 ID 1 -> 0x1111
	_, unit1, pdu1 := sendMBAP(t, conn, 1, 1, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))
	if unit1 != 1 || string(pdu1) != string([]byte{0x03, 0x02, 0x11, 0x11}) {
		t.Fatalf("unit 1 response = % X", pdu1)
	}
	// 单元 ID 2 -> 0x2222
	_, unit2, pdu2 := sendMBAP(t, conn, 2, 2, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))
	if unit2 != 2 || string(pdu2) != string([]byte{0x03, 0x02, 0x22, 0x22}) {
		t.Fatalf("unit 2 response = % X", pdu2)
	}
}

// TestSlaveIgnoresUndefinedUnitID 验证未定义 Unit ID 的请求被忽略（不返回响应），
// 随后正确 ID 的请求仍能得到响应。
func TestSlaveIgnoresUndefinedUnitID(t *testing.T) {
	defs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
	}
	_, _, addr := startMultiSlave(t, defs, false)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write(BuildMBAPFrame(1, 42, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))); err != nil {
		t.Fatal(err)
	}
	// 未定义 ID 无响应；再发正确 ID 应收到正常响应
	tx, unit, _ := sendMBAP(t, conn, 2, 1, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))
	if tx != 2 || unit != 1 {
		t.Fatalf("got tx=%d unit=%d, want 2, 1", tx, unit)
	}
}

// TestSlaveIgnoreUnitIDSharesDefault 验证 IgnoreUnitID=true 时任意 Unit ID 都按默认从站处理。
func TestSlaveIgnoreUnitIDSharesDefault(t *testing.T) {
	defs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 2, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
	}
	_, store, addr := startMultiSlave(t, defs, true)
	_ = store.Get(1).WriteHoldingRegisters(0, []uint16{0xBEEF})
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// 单元 ID 99 不在定义列表，但 IgnoreUnitID 开启 -> 用默认从站(1) 的 0xBEEF
	_, _, pdu := sendMBAP(t, conn, 7, 99, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))
	if string(pdu) != string([]byte{0x03, 0x02, 0xBE, 0xEF}) {
		t.Fatalf("IgnoreUnitID response = % X, want 03 02 BE EF", pdu)
	}
}

// TestSlaveWriteUpdatesOwnUnitDatastore 验证 unit 2 的写请求只影响 unit 2 的数据表。
func TestSlaveWriteUpdatesOwnUnitDatastore(t *testing.T) {
	defs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 2, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
	}
	_, store, addr := startMultiSlave(t, defs, false)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _, pdu := sendMBAP(t, conn, 1, 2, BuildWriteSingleRegisterRequest(3, 0xCAFE))
	if string(pdu) != string(BuildWriteSingleResponse(FuncWriteSingleRegister, 3, 0xCAFE)) {
		t.Fatalf("write response = % X", pdu)
	}
	if got := store.Get(2).ReadHoldingRegisters(3, 1); got[0] != 0xCAFE {
		t.Fatalf("unit 2 holding[3] = %#x, want 0xCAFE", got[0])
	}
	if got := store.Get(1).ReadHoldingRegisters(3, 1); got[0] != 0 {
		t.Fatalf("unit 1 holding[3] = %#x, want 0 (should not be affected)", got[0])
	}
}

// TestSlaveStatusReportsUnits 验证从站状态包含各从站定义与计数。
func TestSlaveStatusReportsUnits(t *testing.T) {
	defs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 5, Datastore: DatastoreConfig{CoilsSize: 4, DiscreteSize: 4, HoldingSize: 4, InputSize: 4}},
	}
	slave, _, addr := startMultiSlave(t, defs, false)
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	sendMBAP(t, conn, 1, 5, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))
	st := slave.Status()
	if len(st.Units) != 2 {
		t.Fatalf("Status().Units len = %d, want 2", len(st.Units))
	}
	found := false
	for _, u := range st.Units {
		if u.UnitID == 5 {
			found = true
			if u.Requests == 0 {
				t.Errorf("unit 5 requests = 0 after one read")
			}
		}
	}
	if !found {
		t.Fatalf("unit 5 not found in Status().Units: %+v", st.Units)
	}
}
