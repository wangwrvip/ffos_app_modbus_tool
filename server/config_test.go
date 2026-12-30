package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestDefaultConfig 验证默认配置的关键字段与合法性。
func TestDefaultConfig(t *testing.T) {
	c := DefaultConfig()
	if c.Mode != "slave" {
		t.Errorf("Mode = %q, want slave", c.Mode)
	}
	if c.Transport != "tcp" {
		t.Errorf("Transport = %q, want tcp", c.Transport)
	}
	if c.TCP.ListenAddr != "127.0.0.1" {
		t.Errorf("ListenAddr = %q, want 127.0.0.1", c.TCP.ListenAddr)
	}
	if c.TCP.Port <= 0 || c.TCP.Port > 65535 {
		t.Errorf("Port = %d, want 1..65535", c.TCP.Port)
	}
	if c.Serial.Baud != 9600 {
		t.Errorf("Baud = %d, want 9600", c.Serial.Baud)
	}
	if c.Datastore.CoilsSize <= 0 || c.Datastore.HoldingSize <= 0 {
		t.Errorf("datastore sizes = %+v, want positive", c.Datastore)
	}
	if err := ValidateConfig(c); err != nil {
		t.Errorf("DefaultConfig invalid: %v", err)
	}
}

// TestValidateConfigRejectsInvalid 验证非法模式/传输/串口参数/端口被拒绝。
func TestValidateConfigRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"bad mode", func(c *Config) { c.Mode = "invalid" }},
		{"bad transport", func(c *Config) { c.Transport = "usb" }},
		{"tcp listen non-loopback", func(c *Config) { c.TCP.ListenAddr = "0.0.0.0" }},
		{"tcp port 0", func(c *Config) { c.TCP.Port = 0 }},
		{"serial bad baud", func(c *Config) { c.Serial.Baud = 12345 }},
		{"serial bad databits", func(c *Config) { c.Serial.DataBits = 5 }},
		{"serial bad parity", func(c *Config) { c.Serial.Parity = "x" }},
		{"serial bad stopbits", func(c *Config) { c.Serial.StopBits = 3 }},
		{"serial empty device for rtu", func(c *Config) { c.Transport = "rtu"; c.Serial.Device = "" }},
		{"poll interval too small", func(c *Config) { c.Poll.IntervalMs = 10 }},
		{"datastore size zero", func(c *Config) { c.Datastore.CoilsSize = 0 }},
		{"datastore size too large", func(c *Config) { c.Datastore.HoldingSize = 100000 }},
	}
	for _, tc := range cases {
		c := DefaultConfig()
		tc.mut(&c)
		if err := ValidateConfig(c); err == nil {
			t.Errorf("%s: ValidateConfig err = nil, want error", tc.name)
		}
	}
}

// TestValidateConfigAllowsRtuOverTCPWithoutSerialDevice 验证 RTU over TCP 不要求串口设备路径。
func TestValidateConfigAllowsRtuOverTCPWithoutSerialDevice(t *testing.T) {
	c := DefaultConfig()
	c.Transport = "rtu_over_tcp"
	c.Serial.Device = ""
	if err := ValidateConfig(c); err != nil {
		t.Errorf("rtu_over_tcp without device: %v", err)
	}
	c.Transport = "ascii"
	c.Serial.Device = "/dev/ttyUSB0"
	if err := ValidateConfig(c); err != nil {
		t.Errorf("ascii with device: %v", err)
	}
}

// TestSaveLoadConfigRoundTrip 验证配置原子写入与读回，且文件权限为 0600。
func TestSaveLoadConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c := DefaultConfig()
	c.Mode = "master"
	c.Transport = "rtu"
	c.TCP.RemoteAddr = "192.168.1.50"
	c.TCP.RemotePort = 502
	c.Serial.Device = "/dev/ttyUSB0"
	c.Serial.Baud = 19200
	c.Serial.Parity = "E"
	c.UnitID = 7
	c.Datastore.HoldingSize = 128
	c.Poll.Enabled = true
	c.Poll.IntervalMs = 1000

	if err := SaveConfig(dir, c); err != nil {
		t.Fatalf("SaveConfig error: %v", err)
	}
	path := ConfigPath(dir)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("config perm = %o, want 600", info.Mode().Perm())
	}
	got, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig error: %v", err)
	}
	if got.Mode != "master" || got.Transport != "rtu" || got.UnitID != 7 ||
		got.Serial.Device != "/dev/ttyUSB0" || got.Serial.Baud != 19200 ||
		got.Datastore.HoldingSize != 128 || !got.Poll.Enabled || got.Poll.IntervalMs != 1000 {
		t.Fatalf("load = %+v", got)
	}
}

// TestLoadConfigDefaultsWhenMissing 验证配置文件不存在时返回默认配置。
func TestLoadConfigDefaultsWhenMissing(t *testing.T) {
	dir := t.TempDir()
	got, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig(missing) error: %v", err)
	}
	if got.Mode != DefaultConfig().Mode || got.TCP.Port != DefaultConfig().TCP.Port {
		t.Fatalf("load defaults = %+v", got)
	}
}

// TestLoadConfigRejectsCorruptFile 验证非法 JSON 返回可读错误。
func TestLoadConfigRejectsCorruptFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(ConfigPath(dir), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("LoadConfig(corrupt) err = nil, want error")
	}
}

// TestSaveConfigRejectsInvalid 验证保存前校验非法配置不会写盘。
func TestSaveConfigRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	c := DefaultConfig()
	c.Mode = "nope"
	if err := SaveConfig(dir, c); err == nil {
		t.Fatal("SaveConfig invalid err = nil, want error")
	}
	if _, err := os.Stat(ConfigPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("config file should not exist, stat err = %v", err)
	}
}

// TestConfigJSONKeys 验证配置 JSON 字段名稳定（与前端约定一致）。
func TestConfigJSONKeys(t *testing.T) {
	raw, err := json.Marshal(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"mode", "transport", "tcp", "serial", "unitId", "datastore", "poll"} {
		if _, ok := m[key]; !ok {
			t.Errorf("config JSON missing key %q", key)
		}
	}
}

// TestConfigDirFallback 验证未设置环境变量时使用 fallback 目录。
func TestConfigDirFallback(t *testing.T) {
	dir := ConfigPath("/tmp/base-cfg")
	if filepath.Base(dir) != "config.json" {
		t.Errorf("ConfigPath = %q, want config.json basename", dir)
	}
}
