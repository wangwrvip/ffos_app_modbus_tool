package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// slave.go 实现 Modbus 从站引擎：按配置启动 TCP 监听、串口或 RTU over TCP，
// 读取帧、按单元 ID 过滤、分发功能码到四区数据表并写回响应；同时记录通讯日志与统计。

// SlaveUnitStatus 是单个从站 ID 的统计快照。
type SlaveUnitStatus struct {
	UnitID   byte   `json:"unitId"`   // 从站 Unit ID
	Requests uint64 `json:"requests"` // 该 ID 已处理请求数
	Errors   uint64 `json:"errors"`   // 该 ID 异常/错误计数
}

// SlaveStatus 是从站运行状态的快照。
type SlaveStatus struct {
	Running     bool              `json:"running"`     // 是否正在运行
	Transport   string            `json:"transport"`   // 当前传输方式
	Addr        string            `json:"addr"`        // 监听地址或串口路径
	Requests    uint64            `json:"requests"`    // 已处理请求数（全部 ID 合计）
	Errors      uint64            `json:"errors"`      // 错误/异常响应计数
	LastError   string            `json:"lastError"`   // 最近一次错误
	Connections int               `json:"connections"` // 当前 TCP 连接数
	Units       []SlaveUnitStatus `json:"units"`       // 各从站 ID 的处理计数
	IgnoreUnit  bool              `json:"ignoreUnit"`  // 是否忽略 Unit ID（全部按默认从站处理）
}

// Slave 是 Modbus 从站模拟器（支持多从站 ID，按报文 Unit ID 路由到各自数据表）。
type Slave struct {
	cfg    Config          // 当前运行配置
	store  *DatastoreStore // 多从站数据表存储（按 Unit ID）
	logs   *LogBuffer      // 通讯日志
	stopCh chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	ln     net.Listener
	serial *SerialPort
	addr   string
	run    bool

	// onPersist 是写请求完成后的持久化回调（由 App 注入）；nil 表示不持久化。
	persistMu sync.Mutex
	onPersist func()

	// unitStats 记录各 Unit ID 的请求/错误计数（单位统计，mu 保护）。
	unitStats map[byte]*SlaveUnitStatus

	requests uint64 // 已处理请求数（原子访问）
	errCount uint64 // 异常/错误计数（原子访问）
	lastErr  string // 最近错误（mu 保护）
	conns    int    // 当前连接数（mu 保护）
}

// setPersist 设置写请求完成后的持久化回调（nil 表示不持久化）。
// 参数：fn —— 回调函数（通常为 App.persistDatastoreQuiet）
func (s *Slave) setPersist(fn func()) {
	s.persistMu.Lock()
	s.onPersist = fn
	s.persistMu.Unlock()
}

// notifyPersist 在写请求修改数据表后调用持久化回调（如已注入）。
func (s *Slave) notifyPersist() {
	s.persistMu.Lock()
	fn := s.onPersist
	s.persistMu.Unlock()
	if fn != nil {
		fn()
	}
}

// NewSlave 创建单从站实例（不启动，兼容单从站调用与旧测试）。
// 参数：cfg —— 从站配置（需已校验）；ds —— 单从站数据表（直接作为该从站的数据表，
// 外部持有者可看到写入结果）；logs —— 日志缓冲。多从站请用 NewSlaveStore。
func NewSlave(cfg Config, ds *Datastore, logs *LogBuffer) *Slave {
	// 单从站兼容路径：以 cfg.UnitID 为唯一从站 ID，直接使用传入的 ds（不复制）。
	def := SlaveDef{UnitID: cfg.UnitID, Datastore: cfg.Datastore}
	if ds != nil {
		sizes := ds.Sizes()
		def.Datastore = DatastoreConfig{
			CoilsSize: sizes.Coils, DiscreteSize: sizes.Discrete,
			HoldingSize: sizes.Holding, InputSize: sizes.Input,
		}
	}
	cfg.Slaves = []SlaveDef{def}
	store := &DatastoreStore{defs: []SlaveDef{def}, store: map[byte]*Datastore{cfg.UnitID: ds}}
	return NewSlaveStore(cfg, store, logs)
}

// NewSlaveStore 按多从站数据表存储创建从站实例（不启动）。
// 参数：cfg —— 从站配置（需已校验）；store —— 多从站数据表存储；logs —— 日志缓冲
func NewSlaveStore(cfg Config, store *DatastoreStore, logs *LogBuffer) *Slave {
	s := &Slave{cfg: cfg, store: store, logs: logs, stopCh: make(chan struct{}),
		unitStats: make(map[byte]*SlaveUnitStatus)}
	for _, def := range cfg.Slaves {
		s.unitStats[def.UnitID] = &SlaveUnitStatus{UnitID: def.UnitID}
	}
	return s
}

// Start 按配置启动从站：tcp -> TCP 监听；rtu/ascii -> 打开串口；rtu_over_tcp -> TCP 监听 RTU 帧。
// 返回：启动失败时返回错误（地址占用、串口打不开等）
func (s *Slave) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run {
		return errors.New("slave already running")
	}
	switch s.cfg.Transport {
	case TransportTCP:
		addr := net.JoinHostPort(s.cfg.TCP.ListenAddr, fmt.Sprintf("%d", s.cfg.TCP.Port))
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("listen tcp %s: %w", addr, err)
		}
		s.ln = ln
		s.addr = ln.Addr().String()
		s.run = true
		s.stopCh = make(chan struct{})
		s.wg.Add(1)
		go s.acceptLoop(ln, s.handleTCPConn)
		return nil
	case TransportRTUOverTCP:
		addr := net.JoinHostPort(s.cfg.TCP.ListenAddr, fmt.Sprintf("%d", s.cfg.TCP.Port))
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("listen tcp %s: %w", addr, err)
		}
		s.ln = ln
		s.addr = ln.Addr().String()
		s.run = true
		s.stopCh = make(chan struct{})
		s.wg.Add(1)
		go s.acceptLoop(ln, s.handleRTUTCPConn)
		return nil
	case TransportRTU, TransportASCII:
		port, err := OpenSerial(s.cfg.Serial)
		if err != nil {
			return fmt.Errorf("open serial for slave: %w", err)
		}
		s.serial = port
		s.addr = s.cfg.Serial.Device
		s.run = true
		s.stopCh = make(chan struct{})
		s.wg.Add(1)
		go s.serialLoop(port)
		return nil
	default:
		return fmt.Errorf("unsupported slave transport %q", s.cfg.Transport)
	}
}

// Stop 停止从站并关闭监听/连接/串口。
func (s *Slave) Stop() error {
	s.mu.Lock()
	if !s.run {
		s.mu.Unlock()
		return nil
	}
	s.run = false
	close(s.stopCh)
	ln := s.ln
	serial := s.serial
	s.ln = nil
	s.serial = nil
	s.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	if serial != nil {
		_ = serial.Close()
	}
	s.wg.Wait()
	return nil
}

// Addr 返回当前监听地址或串口路径（未启动时为空）。
func (s *Slave) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

// Status 返回从站运行状态快照。
func (s *Slave) Status() SlaveStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	units := make([]SlaveUnitStatus, 0, len(s.unitStats))
	for _, u := range s.unitStats {
		units = append(units, SlaveUnitStatus{
			UnitID:   u.UnitID,
			Requests: atomic.LoadUint64(&u.Requests),
			Errors:   atomic.LoadUint64(&u.Errors),
		})
	}
	sort.Slice(units, func(i, j int) bool { return units[i].UnitID < units[j].UnitID })
	return SlaveStatus{
		Running:     s.run,
		Transport:   s.cfg.Transport,
		Addr:        s.addr,
		Requests:    atomic.LoadUint64(&s.requests),
		Errors:      atomic.LoadUint64(&s.errCount),
		LastError:   s.lastErr,
		Connections: s.conns,
		Units:       units,
		IgnoreUnit:  s.cfg.IgnoreUnitID,
	}
}

// setError 记录最近错误（mu 保护）。
func (s *Slave) setError(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.lastErr = err.Error()
	s.mu.Unlock()
	atomic.AddUint64(&s.errCount, 1)
}

// acceptLoop 接受 TCP 连接，为每个连接启动处理 goroutine。
func (s *Slave) acceptLoop(ln net.Listener, handler func(net.Conn)) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-s.stopCh:
				return
			default:
				if errors.Is(err, net.ErrClosed) {
					return
				}
				s.setError(err)
				continue
			}
		}
		s.mu.Lock()
		s.conns++
		s.mu.Unlock()
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer func() {
				_ = c.Close()
				s.mu.Lock()
				s.conns--
				s.mu.Unlock()
			}()
			handler(c)
		}(conn)
	}
}

// handleTCPConn 处理 Modbus TCP 连接：按 MBAP 帧循环读取并响应。
func (s *Slave) handleTCPConn(conn net.Conn) {
	for {
		frame, err := ReadMBAPFrame(conn)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return
			}
			s.setError(err)
			return
		}
		hdr, _ := ParseMBAPHeader(frame[:mbapHeaderLen])
		pdu := frame[mbapHeaderLen:]
		s.recordLog("rx", s.cfg.Transport, hdr.UnitID, pdu, frame)
		s.handleRequest(hdr.UnitID, pdu, func(resp []byte) error {
			out := BuildMBAPFrame(hdr.TxID, hdr.UnitID, resp)
			s.recordLog("tx", s.cfg.Transport, hdr.UnitID, resp, out)
			_, werr := conn.Write(out)
			return werr
		})
	}
}

// handleRTUTCPConn 处理 RTU over TCP 连接：按 RTU 帧（CRC16）循环读取并响应。
func (s *Slave) handleRTUTCPConn(conn net.Conn) {
	for {
		frame, err := ReadRTUFrame(conn, 100*time.Millisecond, 256)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return
			}
			if errors.Is(err, errInvalidFrame) {
				s.setError(err)
				continue
			}
			return
		}
		unit, pdu, err := ParseRTUFrame(frame)
		if err != nil {
			s.setError(err)
			continue
		}
		s.recordLog("rx", TransportRTUOverTCP, unit, pdu, frame)
		s.handleRequest(unit, pdu, func(resp []byte) error {
			out := BuildRTUFrame(unit, resp)
			s.recordLog("tx", TransportRTUOverTCP, unit, resp, out)
			_, werr := conn.Write(out)
			return werr
		})
	}
}

// serialLoop 处理串口上的 RTU 或 ASCII 帧循环。
func (s *Slave) serialLoop(port *SerialPort) {
	defer s.wg.Done()
	if s.cfg.Transport == TransportASCII {
		for {
			// ASCII 串口没有帧间隔超时：阻塞读到完整 CRLF 帧或出错。
			frame, err := ReadASCIIFrame(port)
			if err != nil {
				select {
				case <-s.stopCh:
					return
				default:
				}
				if errors.Is(err, io.EOF) {
					return
				}
				if isTimeoutError(err) {
					continue
				}
				s.setError(err)
				continue
			}
			unit, pdu, err := ParseASCIIFrame(frame)
			if err != nil {
				s.setError(err)
				continue
			}
			s.recordLog("rx", TransportASCII, unit, pdu, frame)
			s.handleRequest(unit, pdu, func(resp []byte) error {
				out := BuildASCIIFrame(unit, resp)
				s.recordLog("tx", TransportASCII, unit, resp, out)
				_, werr := port.Write(out)
				return werr
			})
		}
	}
	for {
		// RTU 串口：字节间空闲超时即帧结束；超时本身不算错误。
		frame, err := ReadRTUFrame(port, 50*time.Millisecond, 256)
		if err != nil {
			select {
			case <-s.stopCh:
				return
			default:
			}
			if errors.Is(err, io.EOF) {
				return
			}
			if isTimeoutError(err) {
				continue
			}
			if errors.Is(err, errInvalidFrame) {
				s.setError(err)
				continue
			}
			s.setError(err)
			continue
		}
		unit, pdu, err := ParseRTUFrame(frame)
		if err != nil {
			s.setError(err)
			continue
		}
		s.recordLog("rx", TransportRTU, unit, pdu, frame)
		s.handleRequest(unit, pdu, func(resp []byte) error {
			out := BuildRTUFrame(unit, resp)
			s.recordLog("tx", TransportRTU, unit, resp, out)
			_, werr := port.Write(out)
			return werr
		})
	}
}

// recordLog 记录一条收发日志（摘要由 PDU 推出）。
func (s *Slave) recordLog(direction, transport string, unitID byte, pdu, raw []byte) {
	if s.logs == nil {
		return
	}
	s.logs.Add(LogEntry{
		Direction: direction,
		Transport: transport,
		UnitID:    unitID,
		Function:  FunctionOf(pdu),
		Summary:   summaryOfPDU(pdu),
		Raw:       raw,
	})
}

// summaryOfPDU 生成可读的 PDU 摘要（供日志展示）。
func summaryOfPDU(pdu []byte) string {
	if len(pdu) == 0 {
		return "(empty)"
	}
	if pdu[0]&0x80 != 0 && len(pdu) >= 2 {
		return fmt.Sprintf("function %02X exception %02X", pdu[0]&0x7F, pdu[1])
	}
	req, err := ParseRequestPDU(pdu)
	if err == nil {
		switch req.Function {
		case FuncReadCoils, FuncReadDiscreteInputs, FuncReadHoldingRegs, FuncReadInputRegs,
			FuncWriteMultipleCoils, FuncWriteMultipleRegs:
			return fmt.Sprintf("function %02X addr %d qty %d", req.Function, req.Address, req.Quantity)
		default:
			return fmt.Sprintf("function %02X addr %d value %04X", req.Function, req.Address, req.Value)
		}
	}
	resp, err := ParseResponsePDU(pdu)
	if err == nil {
		if resp.IsException() {
			return fmt.Sprintf("function %02X exception %02X", resp.Function, resp.ExceptionCode)
		}
		if len(resp.Registers) > 0 {
			return fmt.Sprintf("function %02X %d registers", resp.Function, len(resp.Registers))
		}
		return fmt.Sprintf("function %02X ok", resp.Function)
	}
	return fmt.Sprintf("raw % X", pdu)
}

// handleRequest 处理一个请求 PDU：按 Unit ID 选从站数据表 -> 解析 -> 校验 -> 执行 -> 写回响应。
// 参数：unitID —— 收到的单元 ID；pdu —— 请求 PDU；write —— 写回响应帧的回调
func (s *Slave) handleRequest(unitID byte, pdu []byte, write func([]byte) error) {
	// 选择目标从站数据表：配置了 IgnoreUnitID（TCP）时所有请求按默认从站处理；
	// 否则按报文 Unit ID 查从站定义，未定义的 ID 按 Modbus 串行语义忽略。
	targetUnit := unitID
	ds := s.store.Get(targetUnit)
	if ds == nil {
		if s.cfg.IgnoreUnitID {
			targetUnit = DefaultSlaveUnit(s.cfg)
			ds = s.store.Get(targetUnit)
		}
		if ds == nil {
			return
		}
	}
	atomic.AddUint64(&s.requests, 1)
	s.touchUnitStats(targetUnit, 0, false)
	if len(pdu) == 0 {
		s.setError(errInvalidPDU)
		return
	}
	// 功能码不在支持列表：按 Modbus 规范返回异常码 01（非法功能），
	// 而不是静默丢弃，保证主站能拿到明确应答。
	if !isSupportedFunction(pdu[0]) {
		atomic.AddUint64(&s.errCount, 1)
		s.touchUnitStats(targetUnit, 1, true)
		_ = write(BuildExceptionResponse(pdu[0]&0x7F, ExcIllegalFunction))
		return
	}
	req, err := ParseRequestPDU(pdu)
	if err != nil {
		// 已知功能码但 PDU 结构非法：记录错误并丢弃，不返回响应
		s.setError(err)
		return
	}
	if code := ValidateRequest(req); code != 0 {
		atomic.AddUint64(&s.errCount, 1)
		s.touchUnitStats(targetUnit, 1, true)
		_ = write(BuildExceptionResponse(req.Function, code))
		return
	}
	resp := s.execute(req, ds)
	if err := write(resp); err != nil {
		s.setError(err)
	}
}

// touchUnitStats 累加指定 Unit ID 的请求/错误计数（mu 保护）。
// 参数：unit —— 目标 Unit ID；errors —— 错误增量；isErr —— 是否计入错误
func (s *Slave) touchUnitStats(unit byte, errors uint64, isErr bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.unitStats[unit]
	if !ok {
		// IgnoreUnitID 时可能按默认从站处理未定义 ID，按需补充统计项
		u = &SlaveUnitStatus{UnitID: unit}
		s.unitStats[unit] = u
	}
	if !isErr {
		atomic.AddUint64(&u.Requests, 1)
	}
	if errors > 0 {
		atomic.AddUint64(&u.Errors, errors)
	}
}

// isSupportedFunction 判断功能码是否属于本从站支持的范围（01/02/03/04/05/06/0F/10）。
func isSupportedFunction(function byte) bool {
	switch function {
	case FuncReadCoils, FuncReadDiscreteInputs, FuncReadHoldingRegs, FuncReadInputRegs,
		FuncWriteSingleCoil, FuncWriteSingleRegister, FuncWriteMultipleCoils, FuncWriteMultipleRegs:
		return true
	}
	return false
}

// execute 在指定从站数据表上执行已校验的请求，返回响应 PDU（正常或异常）。
// 参数：req —— 已校验请求；ds —— 目标从站的数据表
func (s *Slave) execute(req Request, ds *Datastore) []byte {
	switch req.Function {
	case FuncReadCoils:
		bits := ds.ReadCoils(req.Address, req.Quantity)
		if bits == nil {
			return BuildExceptionResponse(req.Function, ExcIllegalDataAddress)
		}
		return BuildReadCoilsResponse(req.Function, bits)
	case FuncReadDiscreteInputs:
		bits := ds.ReadDiscreteInputs(req.Address, req.Quantity)
		if bits == nil {
			return BuildExceptionResponse(req.Function, ExcIllegalDataAddress)
		}
		return BuildReadCoilsResponse(req.Function, bits)
	case FuncReadHoldingRegs:
		regs := ds.ReadHoldingRegisters(req.Address, req.Quantity)
		if regs == nil {
			return BuildExceptionResponse(req.Function, ExcIllegalDataAddress)
		}
		return BuildReadRegistersResponse(req.Function, regs)
	case FuncReadInputRegs:
		regs := ds.ReadInputRegisters(req.Address, req.Quantity)
		if regs == nil {
			return BuildExceptionResponse(req.Function, ExcIllegalDataAddress)
		}
		return BuildReadRegistersResponse(req.Function, regs)
	case FuncWriteSingleCoil:
		on := req.Value == 0xFF00
		if err := ds.WriteCoils(req.Address, []bool{on}); err != nil {
			return BuildExceptionResponse(req.Function, ExcIllegalDataAddress)
		}
		s.notifyPersist()
		return BuildWriteSingleResponse(req.Function, req.Address, req.Value)
	case FuncWriteSingleRegister:
		if err := ds.WriteHoldingRegisters(req.Address, []uint16{req.Value}); err != nil {
			return BuildExceptionResponse(req.Function, ExcIllegalDataAddress)
		}
		s.notifyPersist()
		return BuildWriteSingleResponse(req.Function, req.Address, req.Value)
	case FuncWriteMultipleCoils:
		if err := ds.WriteCoils(req.Address, req.Values); err != nil {
			return BuildExceptionResponse(req.Function, ExcIllegalDataAddress)
		}
		s.notifyPersist()
		return BuildWriteMultipleResponse(req.Function, req.Address, req.Quantity)
	case FuncWriteMultipleRegs:
		if err := ds.WriteHoldingRegisters(req.Address, req.Registers); err != nil {
			return BuildExceptionResponse(req.Function, ExcIllegalDataAddress)
		}
		s.notifyPersist()
		return BuildWriteMultipleResponse(req.Function, req.Address, req.Quantity)
	default:
		return BuildExceptionResponse(req.Function, ExcIllegalFunction)
	}
}
