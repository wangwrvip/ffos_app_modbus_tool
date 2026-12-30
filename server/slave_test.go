package main

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

// startTestSlave 启动一个使用临时端口的 TCP 从站，返回从站与监听地址。
func startTestSlave(t *testing.T, ds *Datastore, unitID byte) (*Slave, string) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Mode = ModeSlave
	cfg.Transport = TransportTCP
	cfg.TCP.ListenAddr = "127.0.0.1"
	cfg.TCP.Port = 0 // 由内核分配临时端口
	cfg.UnitID = unitID
	slave := NewSlave(cfg, ds, NewLogBuffer(100))
	if err := slave.Start(); err != nil {
		t.Fatalf("slave.Start error: %v", err)
	}
	t.Cleanup(func() { _ = slave.Stop() })
	return slave, slave.Addr()
}

// sendMBAP 向连接发送一个 MBAP 帧并读取一个响应帧。
func sendMBAP(t *testing.T, conn net.Conn, txID uint16, unitID byte, pdu []byte) (uint16, byte, []byte) {
	t.Helper()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write(BuildMBAPFrame(txID, unitID, pdu)); err != nil {
		t.Fatalf("write MBAP frame: %v", err)
	}
	frame, err := ReadMBAPFrame(conn)
	if err != nil {
		t.Fatalf("read MBAP frame: %v", err)
	}
	hdr, err := ParseMBAPHeader(frame[:7])
	if err != nil {
		t.Fatalf("parse MBAP header: %v", err)
	}
	return hdr.TxID, hdr.UnitID, frame[7:]
}

// TestSlaveServesReadHoldingRegisters 验证 TCP 从站对功能码 03 读保持寄存器的响应。
func TestSlaveServesReadHoldingRegisters(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 16, Holding: 16, Input: 16})
	if err := ds.WriteHoldingRegisters(0, []uint16{0x0102, 0x0304}); err != nil {
		t.Fatal(err)
	}
	_, addr := startTestSlave(t, ds, 1)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial slave: %v", err)
	}
	defer conn.Close()
	txID, unit, pdu := sendMBAP(t, conn, 0x1234, 0x01, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 2))
	if txID != 0x1234 || unit != 0x01 {
		t.Fatalf("txID=%#x unit=%d, want 0x1234 1", txID, unit)
	}
	want := []byte{0x03, 0x04, 0x01, 0x02, 0x03, 0x04}
	if string(pdu) != string(want) {
		t.Fatalf("pdu = % X, want % X", pdu, want)
	}
}

// TestSlaveHandlesAllFunctionCodes 验证从站对 01/02/04/05/06/0F/10 的请求响应与数据表更新。
func TestSlaveHandlesAllFunctionCodes(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 16, Holding: 16, Input: 16})
	_ = ds.WriteDiscreteInputs(0, []bool{true, false, true, true})
	_ = ds.WriteInputRegisters(0, []uint16{0x0A, 0x0B})
	_, addr := startTestSlave(t, ds, 1)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// 01 读线圈（初始全 false）
	_, _, pdu := sendMBAP(t, conn, 1, 1, BuildReadRequestPDU(FuncReadCoils, 0, 2))
	if string(pdu) != string([]byte{0x01, 0x01, 0x00}) {
		t.Fatalf("01 response = % X", pdu)
	}
	// 02 读离散输入
	_, _, pdu = sendMBAP(t, conn, 2, 1, BuildReadRequestPDU(FuncReadDiscreteInputs, 0, 4))
	if string(pdu) != string([]byte{0x02, 0x01, 0x0D}) {
		t.Fatalf("02 response = % X", pdu)
	}
	// 04 读输入寄存器
	_, _, pdu = sendMBAP(t, conn, 3, 1, BuildReadRequestPDU(FuncReadInputRegs, 0, 2))
	if string(pdu) != string([]byte{0x04, 0x04, 0x00, 0x0A, 0x00, 0x0B}) {
		t.Fatalf("04 response = % X", pdu)
	}
	// 05 写单线圈（开）
	_, _, pdu = sendMBAP(t, conn, 4, 1, BuildWriteSingleCoilRequest(3, true))
	if string(pdu) != string(BuildWriteSingleResponse(FuncWriteSingleCoil, 3, 0xFF00)) {
		t.Fatalf("05 response = % X", pdu)
	}
	if got := ds.ReadCoils(3, 1); !got[0] {
		t.Fatal("coil 3 not set after 05 write")
	}
	// 06 写单寄存器
	_, _, pdu = sendMBAP(t, conn, 5, 1, BuildWriteSingleRegisterRequest(5, 0xABCD))
	if string(pdu) != string(BuildWriteSingleResponse(FuncWriteSingleRegister, 5, 0xABCD)) {
		t.Fatalf("06 response = % X", pdu)
	}
	if got := ds.ReadHoldingRegisters(5, 1); got[0] != 0xABCD {
		t.Fatalf("holding[5] = %#x, want 0xABCD", got[0])
	}
	// 0F 写多线圈
	_, _, pdu = sendMBAP(t, conn, 6, 1, BuildWriteMultipleCoilsRequest(4, []bool{true, true, false, true}))
	if string(pdu) != string(BuildWriteMultipleResponse(FuncWriteMultipleCoils, 4, 4)) {
		t.Fatalf("0F response = % X", pdu)
	}
	if got := ds.ReadCoils(4, 4); !got[0] || !got[1] || got[2] || !got[3] {
		t.Fatalf("coils[4:8] = %v", got)
	}
	// 10 写多寄存器
	_, _, pdu = sendMBAP(t, conn, 7, 1, BuildWriteMultipleRegistersRequest(8, []uint16{1, 2, 3}))
	if string(pdu) != string(BuildWriteMultipleResponse(FuncWriteMultipleRegs, 8, 3)) {
		t.Fatalf("10 response = % X", pdu)
	}
	if got := ds.ReadHoldingRegisters(8, 3); got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("holding[8:11] = %v", got)
	}
}

// TestSlaveReturnsExceptionResponses 验证非法功能码、地址越界、数量越界返回正确异常码。
func TestSlaveReturnsExceptionResponses(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 4, Discrete: 4, Holding: 4, Input: 4})
	_, addr := startTestSlave(t, ds, 1)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// 非法功能码 -> 异常码 01
	_, _, pdu := sendMBAP(t, conn, 1, 1, []byte{0x2B, 0x00, 0x01})
	if string(pdu) != string([]byte{0xAB, 0x01}) {
		t.Fatalf("illegal function response = % X, want AB 01", pdu)
	}
	// 地址越界 -> 异常码 02
	_, _, pdu = sendMBAP(t, conn, 2, 1, BuildReadRequestPDU(FuncReadHoldingRegs, 4, 1))
	if string(pdu) != string([]byte{0x83, 0x02}) {
		t.Fatalf("address out of range response = % X, want 83 02", pdu)
	}
	// 数量越界 -> 异常码 03
	_, _, pdu = sendMBAP(t, conn, 3, 1, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 200))
	if string(pdu) != string([]byte{0x83, 0x03}) {
		t.Fatalf("quantity out of range response = % X, want 83 03", pdu)
	}
	// 写单线圈非法值（05 只接受 0xFF00/0x0000）-> 异常码 03（原始 PDU 构造）
	_, _, pdu = sendMBAP(t, conn, 4, 1, []byte{0x05, 0x00, 0x00, 0x12, 0x34})
	if string(pdu) != string([]byte{0x85, 0x03}) {
		t.Fatalf("bad coil value response = % X, want 85 03", pdu)
	}
}

// TestSlaveIgnoresMismatchedUnitID 验证单元 ID 不匹配的请求被忽略（不返回响应）。
func TestSlaveIgnoresMismatchedUnitID(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 4, Discrete: 4, Holding: 4, Input: 4})
	_, addr := startTestSlave(t, ds, 3)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// 发一个单元 ID=9 的请求；随后发正确 ID=3 的请求，应只收到 ID=3 的响应
	if _, err := conn.Write(BuildMBAPFrame(1, 9, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))); err != nil {
		t.Fatal(err)
	}
	hn, un, _ := sendMBAP(t, conn, 2, 3, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))
	if hn != 2 || un != 3 {
		t.Fatalf("got txID=%d unit=%d, want 2, 3", hn, un)
	}
}

// TestSlaveStartStopStatus 验证从站启动、状态查询与停止。
func TestSlaveStartStopStatus(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 4, Discrete: 4, Holding: 4, Input: 4})
	slave, addr := startTestSlave(t, ds, 1)
	if addr == "" {
		t.Fatal("Addr() empty after Start")
	}
	st := slave.Status()
	if !st.Running {
		t.Fatalf("Status().Running = false after Start")
	}
	if err := slave.Stop(); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if slave.Status().Running {
		t.Fatal("Status().Running = true after Stop")
	}
	// 停止后端口应不再可连
	conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err == nil {
		conn.Close()
		t.Fatal("dial succeeded after Stop")
	}
}

// TestSlaveRawMBAPResponseCheck 直接用原始字节验证 MBAP 响应的长度字段与事务 ID。
func TestSlaveRawMBAPResponseCheck(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 4, Discrete: 4, Holding: 4, Input: 4})
	_ = ds.WriteHoldingRegisters(0, []uint16{0x1234})
	_, addr := startTestSlave(t, ds, 1)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	req := BuildMBAPFrame(0xFFFF, 1, BuildReadRequestPDU(FuncReadHoldingRegs, 0, 1))
	if _, err := conn.Write(req); err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 7+4)
	if _, err := io.ReadFull(conn, raw); err != nil {
		t.Fatalf("read raw response: %v", err)
	}
	if binary.BigEndian.Uint16(raw[0:2]) != 0xFFFF {
		t.Errorf("txID = %#x, want FFFF", binary.BigEndian.Uint16(raw[0:2]))
	}
	if binary.BigEndian.Uint16(raw[4:6]) != uint16(len(raw)-6) {
		t.Errorf("MBAP length = %d, want %d", binary.BigEndian.Uint16(raw[4:6]), len(raw)-6)
	}
}
