package main

import (
	"os"
	"testing"
)

// TestDatastoreStoreIndependentUnits 验证多个从站 ID 各自持有独立的四区数据表。
func TestDatastoreStoreIndependentUnits(t *testing.T) {
	defs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 2, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
	}
	store := NewDatastoreStore(defs)
	ds1 := store.Get(1)
	ds2 := store.Get(2)
	if ds1 == nil || ds2 == nil {
		t.Fatalf("Get(1/2) = %v/%v, want both non-nil", ds1, ds2)
	}
	if err := ds1.WriteHoldingRegisters(0, []uint16{0x1111}); err != nil {
		t.Fatal(err)
	}
	if err := ds2.WriteHoldingRegisters(0, []uint16{0x2222}); err != nil {
		t.Fatal(err)
	}
	if got := ds1.ReadHoldingRegisters(0, 1); got[0] != 0x1111 {
		t.Fatalf("unit 1 holding[0] = %#x, want 0x1111", got[0])
	}
	if got := ds2.ReadHoldingRegisters(0, 1); got[0] != 0x2222 {
		t.Fatalf("unit 2 holding[0] = %#x, want 0x2222", got[0])
	}
	if store.Get(3) != nil {
		t.Fatal("Get(3) = non-nil, want nil for undefined unit")
	}
}

// TestDatastoreStorePersistRoundTrip 验证多从站数据表持久化到 datastores.json 并可读回。
func TestDatastoreStorePersistRoundTrip(t *testing.T) {
	dir := t.TempDir()
	defs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 9, Datastore: DatastoreConfig{CoilsSize: 4, DiscreteSize: 4, HoldingSize: 4, InputSize: 4}},
	}
	store := NewDatastoreStore(defs)
	_ = store.Get(1).WriteHoldingRegisters(1, []uint16{0xAAAA})
	_ = store.Get(9).WriteCoils(2, []bool{true})
	if err := SaveDatastores(dir, store.Snapshots()); err != nil {
		t.Fatalf("SaveDatastores error: %v", err)
	}
	info, err := os.Stat(DatastoresPath(dir))
	if err != nil {
		t.Fatalf("stat datastores file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("datastores perm = %o, want 600", info.Mode().Perm())
	}
	loaded, err := LoadDatastores(dir, defs)
	if err != nil {
		t.Fatalf("LoadDatastores error: %v", err)
	}
	store2 := NewDatastoreStore(defs)
	store2.ImportSnapshots(loaded)
	if got := store2.Get(1).ReadHoldingRegisters(1, 1); len(got) != 1 || got[0] != 0xAAAA {
		t.Fatalf("unit 1 holding[1] = %v, want [0xAAAA]", got)
	}
	if got := store2.Get(9).ReadCoils(2, 1); len(got) != 1 || !got[0] {
		t.Fatalf("unit 9 coil[2] = %v, want [true]", got)
	}
}

// TestDatastoreStoreLegacySingleFile 验证旧单表 datastore.json 兼容归入默认从站。
func TestDatastoreStoreLegacySingleFile(t *testing.T) {
	dir := t.TempDir()
	defs := []SlaveDef{
		{UnitID: 5, Datastore: DatastoreConfig{CoilsSize: 4, DiscreteSize: 4, HoldingSize: 4, InputSize: 4}},
	}
	// 写一份旧格式 datastore.json（单个四区快照，没有 unit 键）
	legacy := `{"coils":[true,false,false,false],"discrete":[false,false,false,false],"holding":[10,20,30,40],"input":[0,0,0,0]}`
	if err := os.WriteFile(DatastorePath(dir), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadDatastores(dir, defs)
	if err != nil {
		t.Fatalf("LoadDatastores legacy error: %v", err)
	}
	snap, ok := loaded[5]
	if !ok || len(snap.Holding) != 4 || snap.Holding[1] != 20 || !snap.Coils[0] {
		t.Fatalf("legacy map[5] = %+v", loaded)
	}
}

// TestDatastoreStoreRebuildKeepsValues 验证配置保存时容量变化重建保留未变 ID 的数据。
func TestDatastoreStoreRebuildKeepsValues(t *testing.T) {
	oldDefs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 2, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
	}
	store := NewDatastoreStore(oldDefs)
	_ = store.Get(1).WriteHoldingRegisters(0, []uint16{0x1234})
	_ = store.Get(2).WriteHoldingRegisters(0, []uint16{0x5678})
	// 新配置：unit 1 容量变大，unit 2 删除，新增 unit 3
	newDefs := []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 16, DiscreteSize: 16, HoldingSize: 16, InputSize: 16}},
		{UnitID: 3, Datastore: DatastoreConfig{CoilsSize: 4, DiscreteSize: 4, HoldingSize: 4, InputSize: 4}},
	}
	store.Rebuild(newDefs)
	if got := store.Get(1).ReadHoldingRegisters(0, 1); len(got) != 1 || got[0] != 0x1234 {
		t.Fatalf("unit 1 holding[0] after rebuild = %v, want [0x1234]", got)
	}
	if store.Get(2) != nil {
		t.Fatal("unit 2 should be removed after rebuild")
	}
	if store.Get(3) == nil {
		t.Fatal("unit 3 should exist after rebuild")
	}
}
