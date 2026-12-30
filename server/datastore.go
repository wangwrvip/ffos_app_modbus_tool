package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// datastore.go 实现 Modbus 从站的四区数据表：线圈（Coils）、离散输入（DiscreteInputs）、
// 保持寄存器（HoldingRegisters）、输入寄存器（InputRegisters）。所有访问均带读写锁，
// 支持快照与按键清空。

// DatastoreSizes 定义四区数据表的容量（各项均为元素个数，必须为正）。
type DatastoreSizes struct {
	Coils    int `json:"coils"`
	Discrete int `json:"discrete"`
	Holding  int `json:"holding"`
	Input    int `json:"input"`
}

// DatastoreSnapshot 是四区数据表的只读快照，供 API 与持久化使用。
type DatastoreSnapshot struct {
	Coils    []bool   `json:"coils"`
	Discrete []bool   `json:"discrete"`
	Holding  []uint16 `json:"holding"`
	Input    []uint16 `json:"input"`
}

// errOutOfRange 表示访问地址超出当前数据表容量。
var errOutOfRange = errors.New("datastore address out of range")

// Datastore 是带锁的四区数据表。
type Datastore struct {
	mu       chan struct{} // 容量为 1 的通道充当读写互斥锁（零依赖、无平台差异）
	coils    []bool
	discrete []bool
	holding  []uint16
	input    []uint16
}

// NewDatastore 按给定容量创建空数据表；容量为 0 的区按 0 长度处理（但配置校验会拒绝 0）。
// 参数：sizes —— 四区容量
// 返回：初始化后的 Datastore
func NewDatastore(sizes DatastoreSizes) *Datastore {
	if sizes.Coils < 0 {
		sizes.Coils = 0
	}
	if sizes.Discrete < 0 {
		sizes.Discrete = 0
	}
	if sizes.Holding < 0 {
		sizes.Holding = 0
	}
	if sizes.Input < 0 {
		sizes.Input = 0
	}
	return &Datastore{
		mu:       make(chan struct{}, 1),
		coils:    make([]bool, sizes.Coils),
		discrete: make([]bool, sizes.Discrete),
		holding:  make([]uint16, sizes.Holding),
		input:    make([]uint16, sizes.Input),
	}
}

// lock 获取独占锁；unlock 释放锁。
func (d *Datastore) lock()   { d.mu <- struct{}{} }
func (d *Datastore) unlock() { <-d.mu }

// ReadCoils 读取线圈区 [address, address+quantity)；越界返回空切片。
func (d *Datastore) ReadCoils(address, quantity uint16) []bool {
	d.lock()
	defer d.unlock()
	return readBits(d.coils, address, quantity)
}

// WriteCoils 写入线圈区；越界返回 errOutOfRange。
func (d *Datastore) WriteCoils(address uint16, values []bool) error {
	d.lock()
	defer d.unlock()
	return writeBits(d.coils, address, values)
}

// ReadDiscreteInputs 读取离散输入区；越界返回空切片。
func (d *Datastore) ReadDiscreteInputs(address, quantity uint16) []bool {
	d.lock()
	defer d.unlock()
	return readBits(d.discrete, address, quantity)
}

// WriteDiscreteInputs 写入离散输入区；越界返回 errOutOfRange。
func (d *Datastore) WriteDiscreteInputs(address uint16, values []bool) error {
	d.lock()
	defer d.unlock()
	return writeBits(d.discrete, address, values)
}

// ReadHoldingRegisters 读取保持寄存器区；越界返回空切片。
func (d *Datastore) ReadHoldingRegisters(address, quantity uint16) []uint16 {
	d.lock()
	defer d.unlock()
	return readRegs(d.holding, address, quantity)
}

// WriteHoldingRegisters 写入保持寄存器区；越界返回 errOutOfRange。
func (d *Datastore) WriteHoldingRegisters(address uint16, values []uint16) error {
	d.lock()
	defer d.unlock()
	return writeRegs(d.holding, address, values)
}

// ReadInputRegisters 读取输入寄存器区；越界返回空切片。
func (d *Datastore) ReadInputRegisters(address, quantity uint16) []uint16 {
	d.lock()
	defer d.unlock()
	return readRegs(d.input, address, quantity)
}

// WriteInputRegisters 写入输入寄存器区；越界返回 errOutOfRange。
func (d *Datastore) WriteInputRegisters(address uint16, values []uint16) error {
	d.lock()
	defer d.unlock()
	return writeRegs(d.input, address, values)
}

// Sizes 返回四区当前容量。
func (d *Datastore) Sizes() DatastoreSizes {
	d.lock()
	defer d.unlock()
	return DatastoreSizes{Coils: len(d.coils), Discrete: len(d.discrete),
		Holding: len(d.holding), Input: len(d.input)}
}

// Snapshot 返回四区数据的独立副本（不共享底层切片）。
func (d *Datastore) Snapshot() DatastoreSnapshot {
	d.lock()
	defer d.unlock()
	return DatastoreSnapshot{
		Coils:    append([]bool(nil), d.coils...),
		Discrete: append([]bool(nil), d.discrete...),
		Holding:  append([]uint16(nil), d.holding...),
		Input:    append([]uint16(nil), d.input...),
	}
}

// ClearAll 清空全部四区（全部置 0/false）。
func (d *Datastore) ClearAll() {
	d.lock()
	defer d.unlock()
	zeroBits(d.coils)
	zeroBits(d.discrete)
	zeroRegs(d.holding)
	zeroRegs(d.input)
}

// ClearArea 清空指定区；area 取 "coils" / "discrete" / "holding" / "input"（其它忽略）。
// 参数：area —— 区名称
func (d *Datastore) ClearArea(area string) {
	d.lock()
	defer d.unlock()
	switch area {
	case "coils":
		zeroBits(d.coils)
	case "discrete":
		zeroBits(d.discrete)
	case "holding":
		zeroRegs(d.holding)
	case "input":
		zeroRegs(d.input)
	}
}

// readBits 读取位区；越界返回空切片。
func readBits(src []bool, address, quantity uint16) []bool {
	if int(address)+int(quantity) > len(src) || quantity == 0 {
		return nil
	}
	out := make([]bool, quantity)
	copy(out, src[address:int(address)+int(quantity)])
	return out
}

// writeBits 写入位区；越界返回 errOutOfRange。
func writeBits(dst []bool, address uint16, values []bool) error {
	if int(address)+len(values) > len(dst) || len(values) == 0 {
		return fmt.Errorf("%w: bits %d+%d > %d", errOutOfRange, address, len(values), len(dst))
	}
	copy(dst[address:], values)
	return nil
}

// readRegs 读取寄存器区；越界返回空切片。
func readRegs(src []uint16, address, quantity uint16) []uint16 {
	if int(address)+int(quantity) > len(src) || quantity == 0 {
		return nil
	}
	out := make([]uint16, quantity)
	copy(out, src[address:int(address)+int(quantity)])
	return out
}

// writeRegs 写入寄存器区；越界返回 errOutOfRange。
func writeRegs(dst []uint16, address uint16, values []uint16) error {
	if int(address)+len(values) > len(dst) {
		return fmt.Errorf("%w: regs %d+%d > %d", errOutOfRange, address, len(values), len(dst))
	}
	if len(values) == 0 {
		return nil
	}
	copy(dst[address:], values)
	return nil
}

// zeroBits 将位区全部置 false。
func zeroBits(s []bool) {
	for i := range s {
		s[i] = false
	}
}

// zeroRegs 将寄存器区全部置 0。
func zeroRegs(s []uint16) {
	for i := range s {
		s[i] = 0
	}
}

// DatastorePath 返回配置目录下的数据表持久化文件路径。
// 参数：dir —— 配置目录
// 返回：`<dir>/datastore.json`
func DatastorePath(dir string) string {
	return filepath.Join(dir, "datastore.json")
}

// SaveDatastore 将四区数据表快照原子写入 `<dir>/datastore.json`（权限 0600）。
// 参数：dir —— 配置目录；snap —— 数据表快照
// 返回：写盘失败时返回错误
func SaveDatastore(dir string, snap DatastoreSnapshot) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create datastore dir: %w", err)
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("encode datastore: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".datastore-*.json")
	if err != nil {
		return fmt.Errorf("create temp datastore: %w", err)
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("chmod temp datastore: %w", err)
	}
	if _, err := temp.Write(raw); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write temp datastore: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temp datastore: %w", err)
	}
	if err := os.Rename(tempName, DatastorePath(dir)); err != nil {
		return fmt.Errorf("replace datastore: %w", err)
	}
	return nil
}

// LoadDatastore 读取 `<dir>/datastore.json` 并适配到给定容量：
// 文件不存在时返回按 sizes 初始化的空快照；文件容量小于 sizes 时保留已有值并补零，
// 大于 sizes 时按 sizes 截断。文件损坏时报错。
// 参数：dir —— 配置目录；sizes —— 当前四区容量
// 返回：适配后的快照；读文件/解码失败返回错误
func LoadDatastore(dir string, sizes DatastoreSizes) (DatastoreSnapshot, error) {
	empty := func() DatastoreSnapshot {
		return DatastoreSnapshot{
			Coils:    make([]bool, maxInt(0, sizes.Coils)),
			Discrete: make([]bool, maxInt(0, sizes.Discrete)),
			Holding:  make([]uint16, maxInt(0, sizes.Holding)),
			Input:    make([]uint16, maxInt(0, sizes.Input)),
		}
	}
	raw, err := os.ReadFile(DatastorePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return empty(), nil
	}
	if err != nil {
		return DatastoreSnapshot{}, fmt.Errorf("read datastore: %w", err)
	}
	var saved DatastoreSnapshot
	if err := json.Unmarshal(raw, &saved); err != nil {
		return DatastoreSnapshot{}, fmt.Errorf("decode datastore: %w", err)
	}
	out := empty()
	copy(out.Coils, saved.Coils)
	copy(out.Discrete, saved.Discrete)
	copy(out.Holding, saved.Holding)
	copy(out.Input, saved.Input)
	return out, nil
}

// maxInt 返回两个整数中的较大者（避免负数容量造成 make panic）。
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Import 将快照内容复制进当前数据表（容量保持不变，越界部分截断）。
// 参数：snap —— 待恢复的快照
func (d *Datastore) Import(snap DatastoreSnapshot) {
	d.lock()
	defer d.unlock()
	copy(d.coils, snap.Coils)
	copy(d.discrete, snap.Discrete)
	copy(d.holding, snap.Holding)
	copy(d.input, snap.Input)
}

// DatastoreStore 管理多个从站 ID 各自的四区数据表（按 Unit ID 映射）。
// 同一从站连接收到的请求按报文 Unit ID 路由到对应数据表。
type DatastoreStore struct {
	mu    sync.RWMutex
	defs  []SlaveDef
	store map[byte]*Datastore
}

// NewDatastoreStore 按从站定义列表创建多从站数据表存储。
// 参数：defs —— 从站定义列表（UnitID 唯一）
// 返回：初始化后的 DatastoreStore
func NewDatastoreStore(defs []SlaveDef) *DatastoreStore {
	s := &DatastoreStore{store: make(map[byte]*Datastore, len(defs))}
	s.Rebuild(defs)
	return s
}

// Rebuild 按新的从站定义列表重建全部数据表：容量未变的 ID 保留原数据，
// 新增的 ID 创建空数据表，被移除的 ID 删除。
// 参数：defs —— 新的从站定义列表
func (s *DatastoreStore) Rebuild(defs []SlaveDef) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.store
	s.defs = append([]SlaveDef(nil), defs...)
	s.store = make(map[byte]*Datastore, len(defs))
	for _, def := range defs {
		sizes := SlaveSizes(def.Datastore)
		if prev, ok := old[def.UnitID]; ok && prev.Sizes() == sizes {
			s.store[def.UnitID] = prev
			continue
		}
		ds := NewDatastore(sizes)
		// 容量变化时保留旧数据中仍在范围内的内容（截断/补零）
		if prev, ok := old[def.UnitID]; ok {
			ds.Import(prev.Snapshot())
		}
		s.store[def.UnitID] = ds
	}
}

// Get 返回指定 Unit ID 的数据表；未定义返回 nil。
// 参数：unit —— 从站 Unit ID
func (s *DatastoreStore) Get(unit byte) *Datastore {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.store[unit]
}

// Defs 返回当前从站定义列表的副本。
func (s *DatastoreStore) Defs() []SlaveDef {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]SlaveDef(nil), s.defs...)
}

// Snapshot 返回指定 Unit ID 的数据表快照；未定义返回空快照与 false。
// 参数：unit —— 从站 Unit ID
// 返回：快照与是否存在
func (s *DatastoreStore) Snapshot(unit byte) (DatastoreSnapshot, bool) {
	ds := s.Get(unit)
	if ds == nil {
		return DatastoreSnapshot{}, false
	}
	return ds.Snapshot(), true
}

// Snapshots 返回全部从站数据表快照（键为 Unit ID），供持久化使用。
func (s *DatastoreStore) Snapshots() map[byte]DatastoreSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[byte]DatastoreSnapshot, len(s.store))
	for unit, ds := range s.store {
		out[unit] = ds.Snapshot()
	}
	return out
}

// ImportSnapshots 把按 Unit ID 的快照批量导入各从站数据表（容量按当前定义）。
// 参数：snaps —— Unit ID 到快照的映射
func (s *DatastoreStore) ImportSnapshots(snaps map[byte]DatastoreSnapshot) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for unit, snap := range snaps {
		if ds, ok := s.store[unit]; ok {
			ds.Import(snap)
		}
	}
}

// ClearAll 清空全部从站的全部四区数据表。
func (s *DatastoreStore) ClearAll() {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, ds := range s.store {
		ds.ClearAll()
	}
}

// ClearUnit 清空指定 Unit ID 的数据表；未定义返回 false。
// 参数：unit —— 从站 Unit ID
func (s *DatastoreStore) ClearUnit(unit byte) bool {
	ds := s.Get(unit)
	if ds == nil {
		return false
	}
	ds.ClearAll()
	return true
}

// DatastoresPath 返回配置目录下的多从站数据表持久化文件路径。
// 参数：dir —— 配置目录
// 返回：`<dir>/datastores.json`
func DatastoresPath(dir string) string {
	return filepath.Join(dir, "datastores.json")
}

// SaveDatastores 将多从站数据表快照原子写入 `<dir>/datastores.json`（0600）。
// 文件格式为 JSON 对象：键为 Unit ID 的十进制字符串，值为 DatastoreSnapshot。
// 参数：dir —— 配置目录；snaps —— Unit ID 到快照的映射
// 返回：写盘失败返回错误
func SaveDatastores(dir string, snaps map[byte]DatastoreSnapshot) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create datastores dir: %w", err)
	}
	byKey := make(map[string]DatastoreSnapshot, len(snaps))
	for unit, snap := range snaps {
		byKey[strconv.Itoa(int(unit))] = snap
	}
	raw, err := json.MarshalIndent(byKey, "", "  ")
	if err != nil {
		return fmt.Errorf("encode datastores: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".datastores-*.json")
	if err != nil {
		return fmt.Errorf("create temp datastores: %w", err)
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("chmod temp datastores: %w", err)
	}
	if _, err := temp.Write(raw); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write temp datastores: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temp datastores: %w", err)
	}
	if err := os.Rename(tempName, DatastoresPath(dir)); err != nil {
		return fmt.Errorf("replace datastores: %w", err)
	}
	return nil
}

// LoadDatastores 读取 `<dir>/datastores.json` 并按 defs 适配容量；文件不存在时返回空映射。
// 兼容旧单表文件 `<dir>/datastore.json`：若 datastores.json 不存在且旧文件存在，
// 则把旧快照归入默认从站（defs 第一个从站 ID）。
// 参数：dir —— 配置目录；defs —— 当前从站定义
// 返回：Unit ID 到快照的映射；读文件或解码失败返回错误
func LoadDatastores(dir string, defs []SlaveDef) (map[byte]DatastoreSnapshot, error) {
	raw, err := os.ReadFile(DatastoresPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		// 兼容旧单表 datastore.json：归入默认从站
		legacy, lerr := os.ReadFile(DatastorePath(dir))
		if lerr == nil {
			var snap DatastoreSnapshot
			if jerr := json.Unmarshal(legacy, &snap); jerr == nil && len(defs) > 0 {
				return map[byte]DatastoreSnapshot{defs[0].UnitID: snap}, nil
			}
		}
		return map[byte]DatastoreSnapshot{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read datastores: %w", err)
	}
	byKey := map[string]DatastoreSnapshot{}
	if err := json.Unmarshal(raw, &byKey); err != nil {
		return nil, fmt.Errorf("decode datastores: %w", err)
	}
	out := make(map[byte]DatastoreSnapshot, len(byKey))
	for key, snap := range byKey {
		n, err := strconv.Atoi(key)
		if err != nil || n < 0 || n > 247 {
			continue
		}
		out[byte(n)] = snap
	}
	return out, nil
}
