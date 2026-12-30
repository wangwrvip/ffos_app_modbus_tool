package main

import (
	"net"
	"sync"
	"testing"
	"time"
)

// fakeSlave 启动一个真实的 TCP 从站（复用 Slave 引擎）用于主站测试。
func fakeSlave(t *testing.T, ds *Datastore, unitID byte) (addr string, stop func()) {
	t.Helper()
	slave, addr := startTestSlave(t, ds, unitID)
	return addr, func() { _ = slave.Stop() }
}

// newTestMaster 构造一个指向给定 TCP 地址的主站。
func newTestMaster(t *testing.T, addr string, unitID byte) *Master {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	var port int
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	cfg := DefaultConfig()
	cfg.Mode = ModeMaster
	cfg.Transport = TransportTCP
	cfg.TCP.RemoteAddr = host
	cfg.TCP.RemotePort = port
	cfg.UnitID = unitID
	return NewMaster(cfg, NewLogBuffer(100), 2*time.Second)
}

// TestMasterReadHoldingRegisters 验证主站 TCP 读保持寄存器并解析响应。
func TestMasterReadHoldingRegisters(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 16, Holding: 16, Input: 16})
	_ = ds.WriteHoldingRegisters(0, []uint16{0x1234, 0x5678})
	addr, stop := fakeSlave(t, ds, 1)
	defer stop()
	m := newTestMaster(t, addr, 1)
	resp, err := m.Read(FuncReadHoldingRegs, 0, 2)
	if err != nil {
		t.Fatalf("Master.Read error: %v", err)
	}
	if len(resp.Registers) != 2 || resp.Registers[0] != 0x1234 || resp.Registers[1] != 0x5678 {
		t.Fatalf("registers = %v", resp.Registers)
	}
}

// TestMasterWriteSingleAndMultiple 验证主站 05/06/0F/10 写请求并核对从站数据表。
func TestMasterWriteSingleAndMultiple(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 16, Holding: 16, Input: 16})
	addr, stop := fakeSlave(t, ds, 1)
	defer stop()
	m := newTestMaster(t, addr, 1)

	if resp, err := m.WriteSingleRegister(2, 0xBEEF); err != nil || resp.Value != 0xBEEF {
		t.Fatalf("WriteSingleRegister resp=%+v err=%v", resp, err)
	}
	if got := ds.ReadHoldingRegisters(2, 1); got[0] != 0xBEEF {
		t.Fatalf("holding[2] = %#x, want 0xBEEF", got[0])
	}
	if _, err := m.WriteSingleCoil(5, true); err != nil {
		t.Fatalf("WriteSingleCoil error: %v", err)
	}
	if got := ds.ReadCoils(5, 1); !got[0] {
		t.Fatal("coil 5 not set")
	}
	if _, err := m.WriteMultipleRegisters(8, []uint16{7, 8, 9}); err != nil {
		t.Fatalf("WriteMultipleRegisters error: %v", err)
	}
	if got := ds.ReadHoldingRegisters(8, 3); got[0] != 7 || got[1] != 8 || got[2] != 9 {
		t.Fatalf("holding[8:11] = %v", got)
	}
	if _, err := m.WriteMultipleCoils(10, []bool{true, false, true}); err != nil {
		t.Fatalf("WriteMultipleCoils error: %v", err)
	}
	if got := ds.ReadCoils(10, 3); !got[0] || got[1] || !got[2] {
		t.Fatalf("coils[10:13] = %v", got)
	}
}

// TestMasterReportsException 验证从站返回异常响应时主站返回异常码。
func TestMasterReportsException(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 16, Holding: 16, Input: 16})
	addr, stop := fakeSlave(t, ds, 1)
	defer stop()
	m := newTestMaster(t, addr, 1)
	// 读地址 100 越界 -> 从站回 83 02
	resp, err := m.Read(FuncReadHoldingRegs, 100, 2)
	if err != nil {
		t.Fatalf("Master.Read err = %v, want nil with exception response", err)
	}
	if !resp.IsException() || resp.ExceptionCode != ExcIllegalDataAddress {
		t.Fatalf("resp = %+v, want exception 02", resp)
	}
}

// TestMasterTimeoutAndDisconnect 验证连接不可用或对端不响应时主站返回错误。
func TestMasterTimeoutAndDisconnect(t *testing.T) {
	// 先绑定一个端口再关闭，构造指定连接被拒的场景
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	m := newTestMaster(t, addr, 1)
	if _, err := m.Read(FuncReadHoldingRegs, 0, 1); err == nil {
		t.Fatal("Master.Read to closed port err = nil, want error")
	}

	// 对端接受连接但永不响应 -> 超时
	slow, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		c, err := slow.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		time.Sleep(600 * time.Millisecond)
	}()
	m2 := newTestMaster(t, slow.Addr().String(), 1)
	m2.timeout = 150 * time.Millisecond
	if _, err := m2.Read(FuncReadHoldingRegs, 0, 1); err == nil {
		t.Fatal("Master.Read timeout err = nil, want error")
	}
	wg.Wait()
}

// TestMasterStatus 验证主站状态中的连接与请求计数。
func TestMasterStatus(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 16, Holding: 16, Input: 16})
	addr, stop := fakeSlave(t, ds, 1)
	defer stop()
	m := newTestMaster(t, addr, 1)
	if _, err := m.Read(FuncReadHoldingRegs, 0, 1); err != nil {
		t.Fatal(err)
	}
	st := m.Status()
	if st.Requests == 0 {
		t.Fatalf("Status().Requests = 0 after one read")
	}
}

// TestMasterASCIIOverTCP 验证 ASCII over TCP 的主站读写（以假 ASCII 从站验证帧格式）。
func TestMasterASCIIOverTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// 假 ASCII 从站：读一个帧、回一个响应（寄存器 0x0042）
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		frame, err := ReadASCIIFrame(c)
		if err != nil {
			return
		}
		_, pdu, err := ParseASCIIFrame(frame)
		if err != nil || len(pdu) < 5 {
			return
		}
		// 按 03 请求地址 0 返回 1 个寄存器 0x0042
		respPDU := BuildReadRegistersResponse(FuncReadHoldingRegs, []uint16{0x0042})
		_, _ = c.Write(BuildASCIIFrame(1, respPDU))
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port := 0
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	cfg := DefaultConfig()
	cfg.Mode = ModeMaster
	cfg.Transport = TransportASCII
	cfg.TCP.RemoteAddr = host
	cfg.TCP.RemotePort = port
	cfg.UnitID = 1
	m := NewMaster(cfg, NewLogBuffer(100), 2*time.Second)
	resp, err := m.Read(FuncReadHoldingRegs, 0, 1)
	if err != nil {
		t.Fatalf("ASCII master read error: %v", err)
	}
	if len(resp.Registers) != 1 || resp.Registers[0] != 0x0042 {
		t.Fatalf("ASCII master registers = %v, want [0x42]", resp.Registers)
	}
}
