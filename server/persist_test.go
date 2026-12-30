package main

import (
	"os"
	"testing"
)

// TestDatastorePersistenceRoundTrip 验证 SaveDatastore/LoadDatastore 往返一致且文件权限 0600。
func TestDatastorePersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sizes := DatastoreSizes{Coils: 8, Discrete: 8, Holding: 8, Input: 8}
	src := NewDatastore(sizes)
	_ = src.WriteCoils(1, []bool{true, false, true})
	_ = src.WriteDiscreteInputs(2, []bool{true})
	_ = src.WriteHoldingRegisters(3, []uint16{0x1234, 0x5678})
	_ = src.WriteInputRegisters(4, []uint16{42})

	if err := SaveDatastore(dir, src.Snapshot()); err != nil {
		t.Fatalf("SaveDatastore error: %v", err)
	}
	info, err := os.Stat(DatastorePath(dir))
	if err != nil {
		t.Fatalf("stat datastore file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("datastore perm = %o, want 600", info.Mode().Perm())
	}
	dst := NewDatastore(sizes)
	snap, err := LoadDatastore(dir, sizes)
	if err != nil {
		t.Fatalf("LoadDatastore error: %v", err)
	}
	_ = dst
	if len(snap.Coils) != 8 || !snap.Coils[1] || snap.Coils[2] || !snap.Coils[3] {
		t.Errorf("coils = %v", snap.Coils)
	}
	if len(snap.Discrete) != 8 || !snap.Discrete[2] {
		t.Errorf("discrete = %v", snap.Discrete)
	}
	if len(snap.Holding) != 8 || snap.Holding[3] != 0x1234 || snap.Holding[4] != 0x5678 {
		t.Errorf("holding = %v", snap.Holding)
	}
	if len(snap.Input) != 8 || snap.Input[4] != 42 {
		t.Errorf("input = %v", snap.Input)
	}
}

// TestLoadDatastoreDefaultsWhenMissing 验证数据表文件不存在时返回与指定容量一致的空快照。
func TestLoadDatastoreDefaultsWhenMissing(t *testing.T) {
	dir := t.TempDir()
	sizes := DatastoreSizes{Coils: 3, Discrete: 4, Holding: 5, Input: 6}
	snap, err := LoadDatastore(dir, sizes)
	if err != nil {
		t.Fatalf("LoadDatastore(missing) error: %v", err)
	}
	if len(snap.Coils) != 3 || len(snap.Discrete) != 4 || len(snap.Holding) != 5 || len(snap.Input) != 6 {
		t.Fatalf("snap sizes = %d/%d/%d/%d, want 3/4/5/6",
			len(snap.Coils), len(snap.Discrete), len(snap.Holding), len(snap.Input))
	}
}

// TestLoadDatastoreAdaptsToSizes 验证文件容量小于当前配置时按当前容量截断/补齐。
func TestLoadDatastoreAdaptsToSizes(t *testing.T) {
	dir := t.TempDir()
	small := DatastoreSizes{Coils: 2, Discrete: 2, Holding: 2, Input: 2}
	src := NewDatastore(small)
	_ = src.WriteHoldingRegisters(1, []uint16{7})
	if err := SaveDatastore(dir, src.Snapshot()); err != nil {
		t.Fatal(err)
	}
	big := DatastoreSizes{Coils: 4, Discrete: 4, Holding: 4, Input: 4}
	snap, err := LoadDatastore(dir, big)
	if err != nil {
		t.Fatalf("LoadDatastore error: %v", err)
	}
	if len(snap.Holding) != 4 || snap.Holding[1] != 7 || snap.Holding[3] != 0 {
		t.Fatalf("adapted holding = %v", snap.Holding)
	}
}

// TestAppRestoresDatastoreAcrossRestart 验证应用重启后从数据表文件恢复内容。
func TestAppRestoresDatastoreAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	app1 := NewApp(dir)
	if err := app1.ds.WriteHoldingRegisters(2, []uint16{0xCAFE}); err != nil {
		t.Fatal(err)
	}
	if err := app1.persistDatastore(); err != nil {
		t.Fatalf("persistDatastore error: %v", err)
	}
	_ = app1.Close()

	app2 := NewApp(dir)
	got := app2.ds.ReadHoldingRegisters(2, 1)
	if len(got) != 1 || got[0] != 0xCAFE {
		t.Fatalf("restored holding[2] = %v, want [0xCAFE]", got)
	}
	_ = app2.Close()
}
