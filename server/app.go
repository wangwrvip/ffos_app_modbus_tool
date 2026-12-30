package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// app.go 实现应用级状态与 HTTP API：配置读写、从站启停与状态、
// 数据表读写/清空、主站读写/轮询、通讯日志、静态资源托管。

// App 聚合配置目录、多从站数据表、从站、主站与日志，并暴露 HTTP 处理器。
type App struct {
	configDir string          // 配置文件目录
	cfg       Config          // 当前配置（mu 保护）
	store     *DatastoreStore // 多从站数据表存储（按 Unit ID）
	ds        *Datastore      // 默认从站数据表（兼容字段：指向 store 中默认从站）
	logs      *LogBuffer      // 通讯日志
	slave     *Slave          // 从站引擎
	master    *Master         // 主站引擎

	mu       sync.Mutex
	pollStop chan struct{} // 轮询停止通道（nil 表示未轮询）
	pollDone chan struct{} // 轮询退出信号
	pollFn   byte          // 轮询使用的功能码
	pollAddr uint16        // 轮询起始地址
	pollQty  uint16        // 轮询数量
}

// NewApp 创建应用实例：读取配置（缺失用默认值）、恢复多从站数据表、初始化引擎。
// 参数：configDir —— 配置目录
// 返回：初始化后的 App
func NewApp(configDir string) *App {
	cfg, err := LoadConfig(configDir)
	if err != nil {
		log.Printf("[modbus] load config failed, use defaults: %v", err)
		cfg = DefaultConfig()
	}
	store := NewDatastoreStore(cfg.Slaves)
	// 恢复各从站数据表（兼容旧单表 datastore.json 归入默认从站）
	if cfg.Datastore.ClearOnStart {
		store.ClearAll()
	} else if snaps, err := LoadDatastores(configDir, cfg.Slaves); err != nil {
		log.Printf("[modbus] load datastores failed, start empty: %v", err)
	} else {
		store.ImportSnapshots(snaps)
	}
	logs := NewLogBuffer(1000)
	defaultDS := store.Get(DefaultSlaveUnit(cfg))
	return &App{
		configDir: configDir,
		cfg:       cfg,
		store:     store,
		ds:        defaultDS,
		logs:      logs,
		slave:     NewSlaveStore(cfg, store, logs),
		master:    NewMaster(cfg, logs, 3*time.Second),
	}
}

// persistDatastore 把全部从站的数据表快照保存到 `<configDir>/datastores.json`。
// 返回：写盘失败返回错误（调用方按需记录日志，不中断请求处理）
func (a *App) persistDatastore() error {
	return SaveDatastores(a.configDir, a.store.Snapshots())
}

// persistDatastoreQuiet 尽力保存数据表：错误只记日志，避免数据表 API 因写盘失败而失败。
func (a *App) persistDatastoreQuiet() {
	if err := a.persistDatastore(); err != nil {
		log.Printf("[modbus] persist datastore failed: %v", err)
	}
}

// Close 停止从站与轮询，释放资源。
func (a *App) Close() error {
	a.stopPoll()
	a.mu.Lock()
	slave := a.slave
	a.mu.Unlock()
	if slave != nil {
		return slave.Stop()
	}
	return nil
}

// Config 返回当前配置副本。
func (a *App) Config() Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Handler 返回 HTTP 处理器：API 路由 + uiDir 静态资源托管。
// 参数：uiDir —— 前端静态资源目录（相对应用工作目录）
// 返回：http.Handler
func (a *App) Handler(uiDir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config", a.handleConfig)
	mux.HandleFunc("/api/slave/start", a.handleSlaveStart)
	mux.HandleFunc("/api/slave/stop", a.handleSlaveStop)
	mux.HandleFunc("/api/slave/status", a.handleSlaveStatus)
	mux.HandleFunc("/api/datastore", a.handleDatastore)
	mux.HandleFunc("/api/datastore/cell", a.handleDatastoreCell)
	mux.HandleFunc("/api/datastore/clear", a.handleDatastoreClear)
	mux.HandleFunc("/api/master/read", a.handleMasterRead)
	mux.HandleFunc("/api/master/write", a.handleMasterWrite)
	mux.HandleFunc("/api/master/poll/start", a.handlePollStart)
	mux.HandleFunc("/api/master/poll/stop", a.handlePollStop)
	mux.HandleFunc("/api/master/status", a.handleMasterStatus)
	mux.HandleFunc("/api/logs", a.handleLogs)
	mux.HandleFunc("/api/hello", a.handleHello)
	mux.Handle("/", http.FileServer(http.Dir(uiDir)))
	return mux
}

// apiError 以统一错误信封 {"error":{"code":..,"message":..}} 返回错误。
func apiError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// apiJSON 以 JSON 返回成功响应。
func apiJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// decodeJSON 解析请求体 JSON；失败时自动返回 400 错误信封。
// 返回：true 表示解析成功（调用方继续处理），false 表示已写回错误响应。
func decodeJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(out); err != nil {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json: "+err.Error())
		return false
	}
	return true
}

// methodAllowed 校验请求方法；不匹配时返回 405 并写回 Allow 头与错误信封。
func methodAllowed(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, m := range methods {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	apiError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED",
		fmt.Sprintf("method %s not allowed", r.Method))
	return false
}

// handleConfig 处理 GET/PUT /api/config。
func (a *App) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		apiJSON(w, http.StatusOK, a.Config())
	case http.MethodPut:
		var c Config
		if !decodeJSON(w, r, &c) {
			return
		}
		if err := ValidateConfig(c); err != nil {
			apiError(w, http.StatusBadRequest, "INVALID_CONFIG", err.Error())
			return
		}
		if err := SaveConfig(a.configDir, c); err != nil {
			apiError(w, http.StatusInternalServerError, "SAVE_FAILED", err.Error())
			return
		}
		a.mu.Lock()
		a.cfg = c
		// 保存配置后按新的从站定义重建多从站数据表（容量未变保留原数据）。
		a.store.Rebuild(c.Slaves)
		a.ds = a.store.Get(DefaultSlaveUnit(c))
		a.mu.Unlock()
		a.master.SetConfig(c)
		a.persistDatastoreQuiet()
		apiJSON(w, http.StatusOK, c)
	default:
		methodAllowed(w, r, http.MethodGet, http.MethodPut)
	}
}

// handleSlaveStart 处理 POST /api/slave/start：按当前配置启动从站。
func (a *App) handleSlaveStart(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodPost) {
		return
	}
	cfg := a.Config()
	if cfg.Datastore.ClearOnStart {
		a.store.ClearAll()
		a.persistDatastoreQuiet()
	}
	a.mu.Lock()
	// 启动前按当前配置重建数据表存储（配置保存后即已同步；此处确保一致）
	store := a.store
	slave := NewSlaveStore(cfg, store, a.logs)
	// 从站写请求修改数据表后落盘，重启后恢复
	slave.setPersist(a.persistDatastoreQuiet)
	a.slave = slave
	a.mu.Unlock()
	if err := slave.Start(); err != nil {
		apiError(w, http.StatusInternalServerError, "SLAVE_START_FAILED", err.Error())
		return
	}
	apiJSON(w, http.StatusOK, slave.Status())
}

// handleSlaveStop 处理 POST /api/slave/stop。
func (a *App) handleSlaveStop(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodPost) {
		return
	}
	a.mu.Lock()
	slave := a.slave
	a.mu.Unlock()
	if slave != nil {
		if err := slave.Stop(); err != nil {
			apiError(w, http.StatusInternalServerError, "SLAVE_STOP_FAILED", err.Error())
			return
		}
	}
	apiJSON(w, http.StatusOK, SlaveStatus{Running: false})
}

// handleSlaveStatus 处理 GET /api/slave/status。
func (a *App) handleSlaveStatus(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodGet) {
		return
	}
	a.mu.Lock()
	slave := a.slave
	a.mu.Unlock()
	if slave == nil {
		apiJSON(w, http.StatusOK, SlaveStatus{Running: false})
		return
	}
	apiJSON(w, http.StatusOK, slave.Status())
}

// defaultUnitID 返回当前配置的默认从站 Unit ID。
func (a *App) defaultUnitID() byte {
	return DefaultSlaveUnit(a.Config())
}

// resolveUnit 从查询参数（GET）或请求体字段解析目标从站 ID；未指定用默认从站。
// 参数：w —— 用于写回 400 错误响应；unitSet —— 是否显式指定了 unit；unit —— 指定值
// 返回：目标 Unit ID；undefined 时已写回 400 并返回 (0, false)
func (a *App) resolveUnit(w http.ResponseWriter, unitSet bool, unit byte) (byte, bool) {
	if !unitSet {
		return a.defaultUnitID(), true
	}
	if a.store.Get(unit) == nil {
		apiError(w, http.StatusBadRequest, "UNKNOWN_UNIT",
			fmt.Sprintf("slave unit %d is not defined", unit))
		return 0, false
	}
	return unit, true
}

// handleDatastore 处理 GET /api/datastore?unit=N：返回指定从站（缺省默认）的四区快照。
func (a *App) handleDatastore(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodGet) {
		return
	}
	var (
		unit    byte
		unitSet bool
	)
	if raw := r.URL.Query().Get("unit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 247 {
			apiError(w, http.StatusBadRequest, "BAD_REQUEST", "unit must be 1..247")
			return
		}
		unit = byte(n)
		unitSet = true
	}
	target, ok := a.resolveUnit(w, unitSet, unit)
	if !ok {
		return
	}
	snap, _ := a.store.Snapshot(target)
	apiJSON(w, http.StatusOK, snap)
}

// datastoreCellRequest 是 PUT /api/datastore/cell 的请求体。
type datastoreCellRequest struct {
	Unit    *int   `json:"unit,omitempty"` // 目标从站 Unit ID（缺省默认从站）
	Area    string `json:"area"`           // coils | discrete | holding | input
	Address uint16 `json:"address"`        // 起始地址
	Values  []any  `json:"values"`         // 数值数组：位区为 bool，寄存器区为 0..65535 整数
}

// handleDatastoreCell 处理 PUT /api/datastore/cell：按区写入指定从站的连续单元。
func (a *App) handleDatastoreCell(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodPut) {
		return
	}
	var req datastoreCellRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Values) == 0 {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST", "values must not be empty")
		return
	}
	unitSet := req.Unit != nil
	var unit byte
	if unitSet {
		if *req.Unit < 0 || *req.Unit > 247 {
			apiError(w, http.StatusBadRequest, "BAD_REQUEST", "unit must be 1..247")
			return
		}
		unit = byte(*req.Unit)
	}
	target, ok := a.resolveUnit(w, unitSet, unit)
	if !ok {
		return
	}
	ds := a.store.Get(target)
	if ds == nil {
		apiError(w, http.StatusBadRequest, "UNKNOWN_UNIT",
			fmt.Sprintf("slave unit %d is not defined", target))
		return
	}
	switch req.Area {
	case "coils", "discrete":
		bits := make([]bool, len(req.Values))
		for i, v := range req.Values {
			b, ok := v.(bool)
			if !ok {
				apiError(w, http.StatusBadRequest, "BAD_REQUEST",
					fmt.Sprintf("value %d must be boolean", i))
				return
			}
			bits[i] = b
		}
		var err error
		if req.Area == "coils" {
			err = ds.WriteCoils(req.Address, bits)
		} else {
			err = ds.WriteDiscreteInputs(req.Address, bits)
		}
		if err != nil {
			apiError(w, http.StatusBadRequest, "OUT_OF_RANGE", err.Error())
			return
		}
	case "holding", "input":
		regs := make([]uint16, len(req.Values))
		for i, v := range req.Values {
			n, ok := toInt(v)
			if !ok || n < 0 || n > 65535 {
				apiError(w, http.StatusBadRequest, "BAD_REQUEST",
					fmt.Sprintf("value %d must be integer 0..65535", i))
				return
			}
			regs[i] = uint16(n)
		}
		var err error
		if req.Area == "holding" {
			err = ds.WriteHoldingRegisters(req.Address, regs)
		} else {
			err = ds.WriteInputRegisters(req.Address, regs)
		}
		if err != nil {
			apiError(w, http.StatusBadRequest, "OUT_OF_RANGE", err.Error())
			return
		}
	default:
		apiError(w, http.StatusBadRequest, "BAD_REQUEST",
			fmt.Sprintf("unknown area %q", req.Area))
		return
	}
	a.persistDatastoreQuiet()
	snap, _ := a.store.Snapshot(target)
	apiJSON(w, http.StatusOK, snap)
}

// toInt 把 JSON 解出的 number（float64）或整数转为 int。
func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	}
	return 0, false
}

// datastoreClearRequest 是 POST /api/datastore/clear 的请求体。
type datastoreClearRequest struct {
	Unit *int   `json:"unit,omitempty"` // 目标从站 Unit ID（缺省默认从站）
	Area string `json:"area"`           // 空表示清空全部
}

// handleDatastoreClear 处理 POST /api/datastore/clear：清空指定从站的区或全部。
func (a *App) handleDatastoreClear(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodPost) {
		return
	}
	var req datastoreClearRequest
	if r.Body != nil {
		// 允许空请求体（清空全部）
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		if err := dec.Decode(&req); err != nil && err != io.EOF {
			apiError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json: "+err.Error())
			return
		}
	}
	unitSet := req.Unit != nil
	var unit byte
	if unitSet {
		if *req.Unit < 0 || *req.Unit > 247 {
			apiError(w, http.StatusBadRequest, "BAD_REQUEST", "unit must be 1..247")
			return
		}
		unit = byte(*req.Unit)
	}
	target, ok := a.resolveUnit(w, unitSet, unit)
	if !ok {
		return
	}
	ds := a.store.Get(target)
	if ds == nil {
		apiError(w, http.StatusBadRequest, "UNKNOWN_UNIT",
			fmt.Sprintf("slave unit %d is not defined", target))
		return
	}
	if req.Area == "" {
		ds.ClearAll()
	} else {
		ds.ClearArea(req.Area)
	}
	a.persistDatastoreQuiet()
	snap, _ := a.store.Snapshot(target)
	apiJSON(w, http.StatusOK, snap)
}

// masterReadRequest 是 POST /api/master/read 的请求体。
type masterReadRequest struct {
	Function byte   `json:"function"` // 01/02/03/04
	Address  uint16 `json:"address"`  // 起始地址
	Quantity uint16 `json:"quantity"` // 数量
}

// handleMasterRead 处理 POST /api/master/read：执行一次读请求并返回响应。
func (a *App) handleMasterRead(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodPost) {
		return
	}
	var req masterReadRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	switch req.Function {
	case FuncReadCoils, FuncReadDiscreteInputs, FuncReadHoldingRegs, FuncReadInputRegs:
	default:
		apiError(w, http.StatusBadRequest, "BAD_REQUEST",
			fmt.Sprintf("unsupported read function %#x", req.Function))
		return
	}
	resp, err := a.master.Read(req.Function, req.Address, req.Quantity)
	if err != nil {
		apiError(w, http.StatusBadGateway, "MASTER_ERROR", err.Error())
		return
	}
	apiJSON(w, http.StatusOK, responsePayload(resp))
}

// masterWriteRequest 是 POST /api/master/write 的请求体。
type masterWriteRequest struct {
	Function  byte   `json:"function"`  // 05/06/0F/10
	Address   uint16 `json:"address"`   // 起始地址
	Value     uint16 `json:"value"`     // 05/06 写值
	ValueBool *bool  `json:"valueBool"` // 05 线圈值（可选，优先于 value）
	Values    []any  `json:"values"`    // 0F（bool）/ 10（uint16）
}

// handleMasterWrite 处理 POST /api/master/write：执行一次写请求并返回响应。
func (a *App) handleMasterWrite(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodPost) {
		return
	}
	var req masterWriteRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var (
		resp Response
		err  error
	)
	switch req.Function {
	case FuncWriteSingleCoil:
		on := req.Value == 0xFF00
		if req.ValueBool != nil {
			on = *req.ValueBool
		}
		resp, err = a.master.WriteSingleCoil(req.Address, on)
	case FuncWriteSingleRegister:
		resp, err = a.master.WriteSingleRegister(req.Address, req.Value)
	case FuncWriteMultipleCoils:
		coils := make([]bool, len(req.Values))
		for i, v := range req.Values {
			b, ok := v.(bool)
			if !ok {
				apiError(w, http.StatusBadRequest, "BAD_REQUEST",
					fmt.Sprintf("value %d must be boolean", i))
				return
			}
			coils[i] = b
		}
		resp, err = a.master.WriteMultipleCoils(req.Address, coils)
	case FuncWriteMultipleRegs:
		regs := make([]uint16, len(req.Values))
		for i, v := range req.Values {
			n, ok := toInt(v)
			if !ok || n < 0 || n > 65535 {
				apiError(w, http.StatusBadRequest, "BAD_REQUEST",
					fmt.Sprintf("value %d must be integer 0..65535", i))
				return
			}
			regs[i] = uint16(n)
		}
		resp, err = a.master.WriteMultipleRegisters(req.Address, regs)
	default:
		apiError(w, http.StatusBadRequest, "BAD_REQUEST",
			fmt.Sprintf("unsupported write function %#x", req.Function))
		return
	}
	if err != nil {
		apiError(w, http.StatusBadGateway, "MASTER_ERROR", err.Error())
		return
	}
	apiJSON(w, http.StatusOK, responsePayload(resp))
}

// responsePayload 把 Response 转成 API JSON 载荷。
func responsePayload(resp Response) map[string]any {
	out := map[string]any{
		"function":  resp.Function,
		"exception": resp.IsException(),
	}
	if resp.IsException() {
		out["exceptionCode"] = resp.ExceptionCode
		return out
	}
	if resp.Registers != nil {
		regs := make([]int, len(resp.Registers))
		for i, r := range resp.Registers {
			regs[i] = int(r)
		}
		out["registers"] = regs
	}
	if resp.Values != nil {
		out["values"] = resp.Values
	}
	if resp.Value != 0 || resp.Function == FuncWriteSingleCoil || resp.Function == FuncWriteSingleRegister {
		out["value"] = resp.Value
	}
	return out
}

// pollRequest 是 POST /api/master/poll/start 的请求体。
type pollRequest struct {
	Function   byte   `json:"function"`   // 01/02/03/04
	Address    uint16 `json:"address"`    // 起始地址
	Quantity   uint16 `json:"quantity"`   // 数量
	IntervalMs int    `json:"intervalMs"` // 轮询间隔（缺省用配置值）
}

// handlePollStart 处理 POST /api/master/poll/start：启动周期轮询读。
func (a *App) handlePollStart(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodPost) {
		return
	}
	var req pollRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	switch req.Function {
	case FuncReadCoils, FuncReadDiscreteInputs, FuncReadHoldingRegs, FuncReadInputRegs:
	default:
		apiError(w, http.StatusBadRequest, "BAD_REQUEST",
			fmt.Sprintf("unsupported poll function %#x", req.Function))
		return
	}
	cfg := a.Config()
	interval := req.IntervalMs
	if interval <= 0 {
		interval = cfg.Poll.IntervalMs
	}
	if interval < minPollIntervalMs {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST", "intervalMs too small")
		return
	}
	a.stopPoll()
	a.mu.Lock()
	stop := make(chan struct{})
	done := make(chan struct{})
	a.pollStop = stop
	a.pollDone = done
	a.pollFn, a.pollAddr, a.pollQty = req.Function, req.Address, req.Quantity
	a.mu.Unlock()
	go a.pollLoop(stop, done, time.Duration(interval)*time.Millisecond, req.Function, req.Address, req.Quantity)
	apiJSON(w, http.StatusOK, map[string]any{"polling": true, "intervalMs": interval})
}

// handlePollStop 处理 POST /api/master/poll/stop。
func (a *App) handlePollStop(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodPost) {
		return
	}
	a.stopPoll()
	apiJSON(w, http.StatusOK, map[string]any{"polling": false})
}

// stopPoll 停止正在运行的轮询并等待其退出（幂等）。
func (a *App) stopPoll() {
	a.mu.Lock()
	stop, done := a.pollStop, a.pollDone
	a.pollStop, a.pollDone = nil, nil
	a.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if done != nil {
		<-done
	}
}

// pollLoop 按固定间隔执行主站读请求，直到 stop 关闭。
func (a *App) pollLoop(stop <-chan struct{}, done chan<- struct{}, interval time.Duration,
	function byte, address, quantity uint16) {
	defer close(done)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			_, _ = a.master.Read(function, address, quantity)
		}
	}
}

// handleMasterStatus 处理 GET /api/master/status。
func (a *App) handleMasterStatus(w http.ResponseWriter, r *http.Request) {
	if !methodAllowed(w, r, http.MethodGet) {
		return
	}
	st := a.master.Status()
	a.mu.Lock()
	polling := a.pollStop != nil
	a.mu.Unlock()
	apiJSON(w, http.StatusOK, map[string]any{
		"transport":    st.Transport,
		"connected":    st.Connected,
		"requests":     st.Requests,
		"errors":       st.Errors,
		"lastError":    st.LastError,
		"lastResponse": st.LastResponse,
		"polling":      polling,
	})
}

// handleLogs 处理 GET/DELETE /api/logs。
func (a *App) handleLogs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit := 200
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = n
			}
		}
		apiJSON(w, http.StatusOK, map[string]any{"logs": a.logs.List(limit)})
	case http.MethodDelete:
		a.logs.Clear()
		apiJSON(w, http.StatusOK, map[string]any{"logs": []LogEntry{}})
	default:
		methodAllowed(w, r, http.MethodGet, http.MethodDelete)
	}
}

// handleHello 返回 ffos 注入的身份头信息（保留模板示例接口）。
func (a *App) handleHello(w http.ResponseWriter, r *http.Request) {
	apiJSON(w, http.StatusOK, map[string]string{
		"message": "hello from modbustool",
		"path":    r.URL.Path,
		"query":   r.URL.RawQuery,
		"userId":  r.Header.Get("X-Ffos-User-Id"),
		"user":    r.Header.Get("X-Ffos-User"),
		"role":    r.Header.Get("X-Ffos-Role"),
		"appId":   r.Header.Get("X-Ffos-App-Id"),
		"prefix":  r.Header.Get("X-Forwarded-Prefix"),
	})
}
