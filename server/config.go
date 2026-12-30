package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// config.go 定义应用的持久化配置结构、默认值、校验与原子化 JSON 读写。
// 配置文件位于 `$FFOS_APP_CONFIG_DIR/config.json`（权限 0600）；未设置环境变量时
// 回退到 `./.ffos-dev/config/config.json`。

// 模式与传输方式取值。
const (
	ModeSlave  = "slave"
	ModeMaster = "master"

	TransportTCP        = "tcp"
	TransportRTU        = "rtu"
	TransportRTUOverTCP = "rtu_over_tcp"
	TransportASCII      = "ascii"
)

// 串口参数合法取值范围。
var (
	validBaudRates = map[int]bool{1200: true, 2400: true, 4800: true, 9600: true,
		19200: true, 38400: true, 57600: true, 115200: true}
	validParities = map[string]bool{"N": true, "E": true, "O": true}
	validStopBits = map[int]bool{1: true, 2: true}
)

// 数据表容量与轮询间隔边界。
const (
	minDatastoreSize  = 1
	maxDatastoreSize  = 65536
	minPollIntervalMs = 100
	// maxSlaveDefs 是从站定义列表的数量上限，防止资源滥用。
	maxSlaveDefs = 64
)

// TCPConfig 保存 TCP 连接参数（从站监听与主站远端各用一组字段）。
type TCPConfig struct {
	ListenAddr string `json:"listenAddr"` // 从站监听地址，只允许回环地址
	Port       int    `json:"port"`       // 从站监听端口（1..65535）
	RemoteAddr string `json:"remoteAddr"` // 主站远端地址
	RemotePort int    `json:"remotePort"` // 主站远端端口
}

// SerialConfig 保存串口参数（RTU/ASCII 使用）。
type SerialConfig struct {
	Device   string `json:"device"`   // 串口设备路径，如 /dev/ttyUSB0
	Baud     int    `json:"baud"`     // 波特率
	DataBits int    `json:"dataBits"` // 数据位，固定 8（仅接受 8）
	Parity   string `json:"parity"`   // 校验：N / E / O
	StopBits int    `json:"stopBits"` // 停止位：1 或 2
}

// DatastoreConfig 保存数据表容量与自动清零策略。
type DatastoreConfig struct {
	CoilsSize    int  `json:"coilsSize"`    // 线圈数量
	DiscreteSize int  `json:"discreteSize"` // 离散输入数量
	HoldingSize  int  `json:"holdingSize"`  // 保持寄存器数量
	InputSize    int  `json:"inputSize"`    // 输入寄存器数量
	AutoClear    bool `json:"autoClear"`    // 停止后是否自动清空（预留）
	ClearOnStart bool `json:"clearOnStart"` // 启动/从站启动时清空数据表
}

// PollConfig 保存主站周期轮询参数。
type PollConfig struct {
	Enabled    bool `json:"enabled"`    // 是否启用周期轮询
	IntervalMs int  `json:"intervalMs"` // 轮询间隔（毫秒，>= 100）
}

// SlaveDef 定义一个 Modbus 从站 ID 及其独立的四区数据表容量。
// 同一连接（TCP 监听/串口/RTU over TCP）按报文 Unit ID 分发到对应从站的数据表。
type SlaveDef struct {
	UnitID    byte            `json:"unitId"`    // 从站 ID（1..247；参考 Modbus Slave 允许 0 表示直连源）
	Datastore DatastoreConfig `json:"datastore"` // 该从站的四区数据表容量与清零策略
}

// Config 是应用的完整持久化配置。
type Config struct {
	Mode      string       `json:"mode"`      // "slave" | "master"
	Transport string       `json:"transport"` // "tcp" | "rtu" | "rtu_over_tcp" | "ascii"
	TCP       TCPConfig    `json:"tcp"`
	Serial    SerialConfig `json:"serial"`
	UnitID    byte         `json:"unitId"` // 主站目标单元 ID / 默认从站 ID（1..247）
	Slaves    []SlaveDef   `json:"slaves"` // 从站定义列表（非空；每项 UnitID 唯一）
	// IgnoreUnitID 为 true 时 TCP 请求忽略 Unit ID，全部按默认从站处理
	//（对应 Modbus Slave 的 Ignore Unit ID 选项）。
	IgnoreUnitID bool            `json:"ignoreUnitId"`
	Datastore    DatastoreConfig `json:"datastore"` // 兼容字段：Slaves 为空时作为默认从站配置（旧配置）
	Poll         PollConfig      `json:"poll"`
}

// DefaultConfig 返回一份合法默认配置（从站 TCP 监听 127.0.0.1:1502，数据表各 1000）。
func DefaultConfig() Config {
	ds := DatastoreConfig{
		CoilsSize:    1000,
		DiscreteSize: 1000,
		HoldingSize:  1000,
		InputSize:    1000,
	}
	return Config{
		Mode:      ModeSlave,
		Transport: TransportTCP,
		TCP: TCPConfig{
			ListenAddr: "127.0.0.1",
			Port:       1502,
			RemoteAddr: "127.0.0.1",
			RemotePort: 502,
		},
		Serial: SerialConfig{
			Device:   "",
			Baud:     9600,
			DataBits: 8,
			Parity:   "N",
			StopBits: 1,
		},
		UnitID:    1,
		Slaves:    []SlaveDef{{UnitID: 1, Datastore: ds}},
		Datastore: ds,
		Poll:      PollConfig{Enabled: false, IntervalMs: 1000},
	}
}

// ValidateConfig 校验配置字段；非法时返回可读错误。
// 参数：c —— 待校验配置
// 返回：nil 表示合法
func ValidateConfig(c Config) error {
	if c.Mode != ModeSlave && c.Mode != ModeMaster {
		return fmt.Errorf("invalid mode %q", c.Mode)
	}
	switch c.Transport {
	case TransportTCP:
	case TransportRTU, TransportASCII:
		if c.Serial.Device == "" {
			return fmt.Errorf("transport %q requires serial device", c.Transport)
		}
	case TransportRTUOverTCP:
	default:
		return fmt.Errorf("invalid transport %q", c.Transport)
	}
	if c.TCP.ListenAddr != "127.0.0.1" && c.TCP.ListenAddr != "::1" {
		return fmt.Errorf("tcp listenAddr must be loopback, got %q", c.TCP.ListenAddr)
	}
	if c.TCP.Port < 1 || c.TCP.Port > 65535 {
		return fmt.Errorf("tcp port out of range: %d", c.TCP.Port)
	}
	if c.TCP.RemotePort == 0 {
		return fmt.Errorf("tcp remotePort must be set")
	}
	if c.Serial.Baud != 0 && !validBaudRates[c.Serial.Baud] {
		return fmt.Errorf("unsupported serial baud: %d", c.Serial.Baud)
	}
	if c.Serial.DataBits != 0 && c.Serial.DataBits != 8 {
		return fmt.Errorf("serial dataBits must be 8, got %d", c.Serial.DataBits)
	}
	if c.Serial.Parity != "" && !validParities[c.Serial.Parity] {
		return fmt.Errorf("invalid serial parity %q", c.Serial.Parity)
	}
	if c.Serial.StopBits != 0 && !validStopBits[c.Serial.StopBits] {
		return fmt.Errorf("serial stopBits must be 1 or 2, got %d", c.Serial.StopBits)
	}
	if c.Serial.Baud == 0 {
		c.Serial.Baud = 9600
	}
	if c.Serial.Parity == "" {
		c.Serial.Parity = "N"
	}
	if c.UnitID < 1 || c.UnitID > 247 {
		return fmt.Errorf("unitId out of range: %d", c.UnitID)
	}
	if err := validateDatastoreConfig(c.Datastore); err != nil {
		return err
	}
	// 从站定义列表：非空、数量上限、UnitID 唯一且在 1..247、每项数据表容量合法。
	if len(c.Slaves) == 0 {
		return fmt.Errorf("slaves must not be empty")
	}
	if len(c.Slaves) > maxSlaveDefs {
		return fmt.Errorf("too many slave definitions: %d (max %d)", len(c.Slaves), maxSlaveDefs)
	}
	seen := make(map[byte]struct{}, len(c.Slaves))
	for i, s := range c.Slaves {
		if s.UnitID < 1 || s.UnitID > 247 {
			return fmt.Errorf("slave[%d].unitId out of range: %d", i, s.UnitID)
		}
		if _, dup := seen[s.UnitID]; dup {
			return fmt.Errorf("duplicate slave unitId: %d", s.UnitID)
		}
		seen[s.UnitID] = struct{}{}
		if err := validateDatastoreConfig(s.Datastore); err != nil {
			return fmt.Errorf("slave[%d]: %w", i, err)
		}
	}
	if c.Poll.IntervalMs < minPollIntervalMs {
		return fmt.Errorf("poll intervalMs too small: %d", c.Poll.IntervalMs)
	}
	return nil
}

// validateDatastoreConfig 校验一份四区数据表容量配置。
func validateDatastoreConfig(d DatastoreConfig) error {
	for name, size := range map[string]int{
		"coilsSize": d.CoilsSize, "discreteSize": d.DiscreteSize,
		"holdingSize": d.HoldingSize, "inputSize": d.InputSize,
	} {
		if size < minDatastoreSize || size > maxDatastoreSize {
			return fmt.Errorf("%s out of range: %d", name, size)
		}
	}
	return nil
}

// SlaveSizes 把某从站的数据表配置转为 DatastoreSizes。
// 参数：d —— 数据表配置
// 返回：四区容量
func SlaveSizes(d DatastoreConfig) DatastoreSizes {
	return DatastoreSizes{
		Coils: d.CoilsSize, Discrete: d.DiscreteSize,
		Holding: d.HoldingSize, Input: d.InputSize,
	}
}

// NormalizeConfig 归一旧配置：Slaves 为空时按 UnitID + Datastore 生成默认从站定义，
// 并在保存前调用，确保旧 config.json 能透明升级到多从站模型。
// 参数：c —— 待归一的配置
// 返回：归一后的配置（不改动原值意义）
func NormalizeConfig(c Config) Config {
	if len(c.Slaves) == 0 {
		c.Slaves = []SlaveDef{{UnitID: c.UnitID, Datastore: c.Datastore}}
	}
	return c
}

// DefaultSlaveUnit 返回默认从站 ID（第一个从站定义的 UnitID；无定义时回退 UnitID）。
// 参数：c —— 配置
// 返回：默认从站 ID
func DefaultSlaveUnit(c Config) byte {
	if len(c.Slaves) > 0 {
		return c.Slaves[0].UnitID
	}
	return c.UnitID
}

// ConfigPath 返回给定配置目录下的配置文件路径。
// 参数：dir —— 配置目录
// 返回：`<dir>/config.json`
func ConfigPath(dir string) string {
	return filepath.Join(dir, "config.json")
}

// SaveConfig 校验并原子写入配置到 `<dir>/config.json`（权限 0600）。
// 参数：dir —— 配置目录；c —— 配置
// 返回：校验失败或写盘失败时返回错误；写盘采用同目录临时文件 + 重命名
func SaveConfig(dir string, c Config) error {
	if err := ValidateConfig(c); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if _, err := temp.Write(raw); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tempName, ConfigPath(dir)); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// LoadConfig 从 `<dir>/config.json` 读取配置；文件不存在时返回默认配置。
// 参数：dir —— 配置目录
// 返回：配置；文件损坏或校验失败时返回错误
func LoadConfig(dir string) (Config, error) {
	raw, err := os.ReadFile(ConfigPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	c := DefaultConfig()
	if err := json.Unmarshal(raw, &c); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	// 旧配置文件没有 slaves 字段：按 unitId + datastore 生成默认从站定义。
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err == nil {
		if _, has := probe["slaves"]; !has {
			c.Slaves = nil
		}
	}
	c = NormalizeConfig(c)
	if err := ValidateConfig(c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// configDir 返回配置文件目录：优先 FFOS_APP_CONFIG_DIR，本地回退到 ./.ffos-dev/config。
func configDir() string {
	if dir := os.Getenv("FFOS_APP_CONFIG_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(".", ".ffos-dev", "config")
}
