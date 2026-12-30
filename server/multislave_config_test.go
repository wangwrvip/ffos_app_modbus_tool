package main

import (
	"encoding/json"
	"os"
	"testing"
)

// TestDefaultConfigMultiSlave 验证默认配置含一个默认从站定义，且各字段默认值合理。
func TestDefaultConfigMultiSlave(t *testing.T) {
	c := DefaultConfig()
	if len(c.Slaves) != 1 {
		t.Fatalf("len(Slaves) = %d, want 1", len(c.Slaves))
	}
	if c.Slaves[0].UnitID != 1 {
		t.Errorf("Slaves[0].UnitID = %d, want 1", c.Slaves[0].UnitID)
	}
	if c.Slaves[0].Datastore.HoldingSize != 1000 {
		t.Errorf("Slaves[0].HoldingSize = %d, want 1000", c.Slaves[0].Datastore.HoldingSize)
	}
	if c.IgnoreUnitID {
		t.Error("IgnoreUnitID default = true, want false")
	}
	if err := ValidateConfig(c); err != nil {
		t.Errorf("DefaultConfig invalid: %v", err)
	}
}

// TestValidateConfigSlaves 验证从站定义列表的校验：重复 ID、越界 ID、空列表、容量非法都被拒绝。
func TestValidateConfigSlaves(t *testing.T) {
	base := func() Config {
		c := DefaultConfig()
		c.Slaves = []SlaveDef{
			{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 16, DiscreteSize: 16, HoldingSize: 16, InputSize: 16}},
			{UnitID: 2, Datastore: DatastoreConfig{CoilsSize: 16, DiscreteSize: 16, HoldingSize: 16, InputSize: 16}},
		}
		return c
	}
	if err := ValidateConfig(base()); err != nil {
		t.Fatalf("valid multi-slave config rejected: %v", err)
	}

	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"empty slaves", func(c *Config) { c.Slaves = nil }},
		{"duplicate unit id", func(c *Config) { c.Slaves[1].UnitID = 1 }},
		{"unit id 0", func(c *Config) { c.Slaves[0].UnitID = 0 }},
		{"unit id 248", func(c *Config) { c.Slaves[0].UnitID = 248 }},
		{"slave datastore size zero", func(c *Config) { c.Slaves[0].Datastore.HoldingSize = 0 }},
		{"slave datastore size too large", func(c *Config) { c.Slaves[0].Datastore.CoilsSize = 100000 }},
		{"too many slaves", func(c *Config) {
			// 超过上限 64 个从站
			slaves := make([]SlaveDef, 65)
			for i := range slaves {
				slaves[i] = SlaveDef{UnitID: byte(i + 1), Datastore: DatastoreConfig{CoilsSize: 1, DiscreteSize: 1, HoldingSize: 1, InputSize: 1}}
			}
			c.Slaves = slaves
		}},
	}
	for _, tc := range cases {
		c := base()
		tc.mut(&c)
		if err := ValidateConfig(c); err == nil {
			t.Errorf("%s: ValidateConfig err = nil, want error", tc.name)
		}
	}
}

// TestLoadConfigLegacyWithoutSlaves 验证旧配置（无 slaves 字段）按默认从站（UnitID + Datastore）初始化。
func TestLoadConfigLegacyWithoutSlaves(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"mode":"slave","transport":"tcp","tcp":{"listenAddr":"127.0.0.1","port":1502,"remoteAddr":"127.0.0.1","remotePort":502},"serial":{"device":"","baud":9600,"dataBits":8,"parity":"N","stopBits":1},"unitId":7,"datastore":{"coilsSize":16,"discreteSize":16,"holdingSize":32,"inputSize":16,"clearOnStart":false},"poll":{"enabled":false,"intervalMs":1000}}`
	if err := os.WriteFile(ConfigPath(dir), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig legacy error: %v", err)
	}
	if len(c.Slaves) != 1 || c.Slaves[0].UnitID != 7 {
		t.Fatalf("legacy slaves = %+v, want one slave id 7", c.Slaves)
	}
	if c.Slaves[0].Datastore.HoldingSize != 32 {
		t.Errorf("legacy slave holding = %d, want 32", c.Slaves[0].Datastore.HoldingSize)
	}
}

// TestSaveLoadConfigSlavesRoundTrip 验证多从站定义与 IgnoreUnitID 的持久化往返。
func TestSaveLoadConfigSlavesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c := DefaultConfig()
	c.Slaves = []SlaveDef{
		{UnitID: 1, Datastore: DatastoreConfig{CoilsSize: 8, DiscreteSize: 8, HoldingSize: 8, InputSize: 8}},
		{UnitID: 5, Datastore: DatastoreConfig{CoilsSize: 16, DiscreteSize: 16, HoldingSize: 32, InputSize: 16}},
	}
	c.IgnoreUnitID = true
	if err := SaveConfig(dir, c); err != nil {
		t.Fatalf("SaveConfig error: %v", err)
	}
	got, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig error: %v", err)
	}
	if len(got.Slaves) != 2 || got.Slaves[1].UnitID != 5 || got.Slaves[1].Datastore.HoldingSize != 32 {
		t.Fatalf("loaded slaves = %+v", got.Slaves)
	}
	if !got.IgnoreUnitID {
		t.Error("loaded IgnoreUnitID = false, want true")
	}
}

// TestConfigJSONKeysMultiSlave 验证 slaves 与 ignoreUnitId 出现在配置 JSON 中。
func TestConfigJSONKeysMultiSlave(t *testing.T) {
	raw, err := json.Marshal(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"slaves", "ignoreUnitId"} {
		if _, ok := m[key]; !ok {
			t.Errorf("config JSON missing key %q", key)
		}
	}
}
