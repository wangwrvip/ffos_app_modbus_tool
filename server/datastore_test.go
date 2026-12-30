package main

import "testing"

// TestDatastoreCoilsReadWrite 验证线圈区按位读写与边界越界。
func TestDatastoreCoilsReadWrite(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 8, Holding: 8, Input: 8})
	if got := ds.ReadCoils(0, 4); len(got) != 4 || got[0] || got[3] {
		t.Fatalf("initial coils = %v, want 4 falses", got)
	}
	if err := ds.WriteCoils(2, []bool{true, false, true}); err != nil {
		t.Fatalf("WriteCoils error: %v", err)
	}
	got := ds.ReadCoils(2, 3)
	if !got[0] || got[1] || !got[2] {
		t.Fatalf("coils[2:5] = %v, want [true false true]", got)
	}
	// 越界读写返回错误
	if err := ds.WriteCoils(15, []bool{true, true}); err == nil {
		t.Fatal("WriteCoils out of range err = nil, want error")
	}
	if got := ds.ReadCoils(15, 2); len(got) != 0 {
		t.Fatalf("ReadCoils out of range = %v, want empty", got)
	}
}

// TestDatastoreDiscreteInputs 验证离散输入区读与写（模拟从站数据表可编辑）。
func TestDatastoreDiscreteInputs(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 8, Discrete: 8, Holding: 8, Input: 8})
	if err := ds.WriteDiscreteInputs(1, []bool{true, true}); err != nil {
		t.Fatalf("WriteDiscreteInputs error: %v", err)
	}
	got := ds.ReadDiscreteInputs(1, 2)
	if !got[0] || !got[1] {
		t.Fatalf("discrete[1:3] = %v, want true true", got)
	}
}

// TestDatastoreRegisters 验证保持寄存器与输入寄存器的读写及越界。
func TestDatastoreRegisters(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 8, Discrete: 8, Holding: 8, Input: 8})
	if err := ds.WriteHoldingRegisters(0, []uint16{0x1234, 0x5678}); err != nil {
		t.Fatalf("WriteHoldingRegisters error: %v", err)
	}
	got := ds.ReadHoldingRegisters(0, 2)
	if len(got) != 2 || got[0] != 0x1234 || got[1] != 0x5678 {
		t.Fatalf("holding = %v, want [0x1234 0x5678]", got)
	}
	if err := ds.WriteInputRegisters(7, []uint16{1, 2}); err == nil {
		t.Fatal("WriteInputRegisters out of range err = nil, want error")
	}
	if got := ds.ReadInputRegisters(0, 3); len(got) != 3 {
		t.Fatalf("input len = %d, want 3", len(got))
	}
	// 写入零个元素是合法的空操作
	if err := ds.WriteHoldingRegisters(0, nil); err != nil {
		t.Fatalf("WriteHoldingRegisters(nil) error: %v", err)
	}
}

// TestDatastoreSnapshots 验证四区快照与清空。
func TestDatastoreSnapshots(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 4, Discrete: 4, Holding: 4, Input: 4})
	if err := ds.WriteCoils(0, []bool{true, true, false, true}); err != nil {
		t.Fatal(err)
	}
	if err := ds.WriteHoldingRegisters(1, []uint16{42}); err != nil {
		t.Fatal(err)
	}
	snap := ds.Snapshot()
	if len(snap.Coils) != 4 || !snap.Coils[0] || snap.Coils[2] || !snap.Coils[3] {
		t.Fatalf("snapshot coils = %v", snap.Coils)
	}
	if len(snap.Holding) != 4 || snap.Holding[1] != 42 {
		t.Fatalf("snapshot holding = %v", snap.Holding)
	}
	ds.ClearAll()
	snap = ds.Snapshot()
	for i, v := range snap.Coils {
		if v {
			t.Errorf("after ClearAll coils[%d] = true", i)
		}
	}
	if snap.Holding[1] != 0 {
		t.Errorf("after ClearAll holding[1] = %d, want 0", snap.Holding[1])
	}
}

// TestDatastoreClearSingleArea 验证只清空指定区。
func TestDatastoreClearSingleArea(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 4, Discrete: 4, Holding: 4, Input: 4})
	_ = ds.WriteCoils(0, []bool{true})
	_ = ds.WriteHoldingRegisters(0, []uint16{7})
	ds.ClearArea("holding")
	snap := ds.Snapshot()
	if !snap.Coils[0] {
		t.Error("ClearArea holding should not touch coils")
	}
	if snap.Holding[0] != 0 {
		t.Error("ClearArea holding should clear holding")
	}
}

// TestDatastoreConcurrentAccess 验证并发读写不产生数据竞争（配合 -race 效果更明确）。
func TestDatastoreConcurrentAccess(t *testing.T) {
	ds := NewDatastore(DatastoreSizes{Coils: 32, Discrete: 32, Holding: 32, Input: 32})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			_ = ds.WriteHoldingRegisters(0, []uint16{uint16(i)})
			_ = ds.ReadHoldingRegisters(0, 4)
		}
		close(done)
	}()
	for i := 0; i < 100; i++ {
		_ = ds.WriteCoils(0, []bool{true, false})
		_ = ds.ReadCoils(0, 4)
	}
	<-done
}
