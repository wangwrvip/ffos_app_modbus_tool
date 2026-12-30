package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// master.go 实现 Modbus 主站调试引擎：按配置向 TCP / RTU over TCP / 串口 / ASCII
// 设备发送读/写请求并解析响应，支持异常码、超时与断连处理。

// MasterStatus 是主站运行状态的快照。
type MasterStatus struct {
	Transport    string `json:"transport"`    // 传输方式
	Connected    bool   `json:"connected"`    // 最近一次连接是否成功
	Requests     uint64 `json:"requests"`     // 已发送请求数
	Errors       uint64 `json:"errors"`       // 失败次数
	LastError    string `json:"lastError"`    // 最近一次错误
	LastResponse string `json:"lastResponse"` // 最近一次响应摘要
}

// Master 是 Modbus 主站调试器。
type Master struct {
	cfg       Config
	logs      *LogBuffer
	timeout   time.Duration // 单次请求超时
	txID      uint32        // 事务 ID 计数器（原子访问）
	mu        sync.Mutex
	connected bool
	lastErr   string
	lastResp  string
	requests  uint64
	errors    uint64
}

// NewMaster 创建主站实例。
// 参数：cfg —— 主站配置；logs —— 日志缓冲；timeout —— 单次请求超时（<=0 用 3 秒）
func NewMaster(cfg Config, logs *LogBuffer, timeout time.Duration) *Master {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &Master{cfg: cfg, logs: logs, timeout: timeout}
}

// SetConfig 更新主站配置（用于页面保存配置后重新配置）。
func (m *Master) SetConfig(cfg Config) {
	m.mu.Lock()
	m.cfg = cfg
	m.mu.Unlock()
}

// Status 返回主站状态快照。
func (m *Master) Status() MasterStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return MasterStatus{
		Transport:    m.cfg.Transport,
		Connected:    m.connected,
		Requests:     atomic.LoadUint64(&m.requests),
		Errors:       atomic.LoadUint64(&m.errors),
		LastError:    m.lastErr,
		LastResponse: m.lastResp,
	}
}

// nextTxID 返回递增的事务 ID。
func (m *Master) nextTxID() uint16 {
	id := atomic.AddUint32(&m.txID, 1)
	return uint16(id)
}

// recordError 记录最近错误并累加错误计数。
func (m *Master) recordError(err error) {
	if err == nil {
		return
	}
	m.mu.Lock()
	m.lastErr = err.Error()
	m.connected = false
	m.mu.Unlock()
	atomic.AddUint64(&m.errors, 1)
}

// recordResponse 记录最近响应摘要并累加请求数。
func (m *Master) recordResponse(resp Response) {
	m.mu.Lock()
	m.connected = true
	m.lastResp = summaryOfResponse(resp)
	m.mu.Unlock()
	atomic.AddUint64(&m.requests, 1)
}

// summaryOfResponse 生成响应摘要。
func summaryOfResponse(resp Response) string {
	if resp.IsException() {
		return fmt.Sprintf("exception %02X", resp.ExceptionCode)
	}
	if len(resp.Registers) > 0 {
		return fmt.Sprintf("%d registers", len(resp.Registers))
	}
	if len(resp.Values) > 0 {
		return fmt.Sprintf("%d bits", len(resp.Values))
	}
	return "ok"
}

// Read 发送 01/02/03/04 读请求。
// 参数：function —— 功能码；address —— 起始地址；quantity —— 数量
// 返回：响应（可能为异常响应，此时 error 为 nil）；传输/超时/解析失败返回 error
func (m *Master) Read(function byte, address, quantity uint16) (Response, error) {
	req := Request{Function: function, Address: address, Quantity: quantity}
	if code := ValidateRequest(req); code != 0 {
		return Response{}, fmt.Errorf("invalid read request: exception %02X", code)
	}
	return m.Exchange(BuildReadRequestPDU(function, address, quantity))
}

// WriteSingleRegister 发送 06 写单寄存器请求。
func (m *Master) WriteSingleRegister(address, value uint16) (Response, error) {
	return m.Exchange(BuildWriteSingleRegisterRequest(address, value))
}

// WriteSingleCoil 发送 05 写单线圈请求。
func (m *Master) WriteSingleCoil(address uint16, on bool) (Response, error) {
	return m.Exchange(BuildWriteSingleCoilRequest(address, on))
}

// WriteMultipleRegisters 发送 10 写多寄存器请求。
func (m *Master) WriteMultipleRegisters(address uint16, registers []uint16) (Response, error) {
	if len(registers) == 0 || len(registers) > MaxWriteMultipleRegs {
		return Response{}, fmt.Errorf("invalid register count %d", len(registers))
	}
	return m.Exchange(BuildWriteMultipleRegistersRequest(address, registers))
}

// WriteMultipleCoils 发送 0F 写多线圈请求。
func (m *Master) WriteMultipleCoils(address uint16, coils []bool) (Response, error) {
	if len(coils) == 0 || len(coils) > MaxWriteMultipleCoils {
		return Response{}, fmt.Errorf("invalid coil count %d", len(coils))
	}
	return m.Exchange(BuildWriteMultipleCoilsRequest(address, coils))
}

// Exchange 发送一个请求 PDU 并等待、解析响应 PDU。
// 参数：pdu —— 请求 PDU
// 返回：响应；传输失败、超时、帧校验失败或响应无法解析时返回 error
func (m *Master) Exchange(pdu []byte) (Response, error) {
	var (
		resp Response
		err  error
	)
	switch m.cfg.Transport {
	case TransportTCP:
		resp, err = m.exchangeTCP(pdu)
	case TransportRTUOverTCP:
		resp, err = m.exchangeRTUTCP(pdu)
	case TransportASCII:
		resp, err = m.exchangeASCII(pdu)
	case TransportRTU:
		resp, err = m.exchangeSerialRTU(pdu)
	default:
		err = fmt.Errorf("unsupported master transport %q", m.cfg.Transport)
	}
	if err != nil {
		m.recordError(err)
		return Response{}, err
	}
	// 业务异常响应不算传输错误：记录响应并返回
	m.recordResponse(resp)
	return resp, nil
}

// dialTCP 连接主站配置的远端地址。
func (m *Master) dialTCP() (net.Conn, error) {
	addr := net.JoinHostPort(m.cfg.TCP.RemoteAddr, fmt.Sprintf("%d", m.cfg.TCP.RemotePort))
	conn, err := net.DialTimeout("tcp", addr, m.timeout)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Now().Add(m.timeout))
	return conn, nil
}

// exchangeTCP 通过 Modbus TCP 发送并接收一帧。
func (m *Master) exchangeTCP(pdu []byte) (Response, error) {
	conn, err := m.dialTCP()
	if err != nil {
		return Response{}, err
	}
	defer conn.Close()
	txID := m.nextTxID()
	frame := BuildMBAPFrame(txID, m.cfg.UnitID, pdu)
	m.recordLog("tx", m.cfg.Transport, pdu, frame)
	if _, err := conn.Write(frame); err != nil {
		return Response{}, fmt.Errorf("write tcp frame: %w", err)
	}
	respFrame, err := ReadMBAPFrame(conn)
	if err != nil {
		return Response{}, fmt.Errorf("read tcp response: %w", err)
	}
	m.recordLog("rx", m.cfg.Transport, respFrame[mbapHeaderLen:], respFrame)
	hdr, err := ParseMBAPHeader(respFrame[:mbapHeaderLen])
	if err != nil {
		return Response{}, err
	}
	if hdr.TxID != txID {
		return Response{}, fmt.Errorf("txID mismatch: got %#x want %#x", hdr.TxID, txID)
	}
	if hdr.UnitID != m.cfg.UnitID {
		return Response{}, fmt.Errorf("unit id mismatch: got %d want %d", hdr.UnitID, m.cfg.UnitID)
	}
	return ParseResponsePDU(respFrame[mbapHeaderLen:])
}

// exchangeRTUTCP 通过 RTU over TCP 发送并接收一帧。
func (m *Master) exchangeRTUTCP(pdu []byte) (Response, error) {
	conn, err := m.dialTCP()
	if err != nil {
		return Response{}, err
	}
	defer conn.Close()
	frame := BuildRTUFrame(m.cfg.UnitID, pdu)
	m.recordLog("tx", TransportRTUOverTCP, pdu, frame)
	if _, err := conn.Write(frame); err != nil {
		return Response{}, fmt.Errorf("write rtu frame: %w", err)
	}
	respFrame, err := ReadRTUFrame(conn, 80*time.Millisecond, 256)
	if err != nil {
		return Response{}, fmt.Errorf("read rtu response: %w", err)
	}
	unit, respPDU, err := ParseRTUFrame(respFrame)
	if err != nil {
		return Response{}, err
	}
	if unit != m.cfg.UnitID {
		return Response{}, fmt.Errorf("unit id mismatch: got %d want %d", unit, m.cfg.UnitID)
	}
	m.recordLog("rx", TransportRTUOverTCP, respPDU, respFrame)
	return ParseResponsePDU(respPDU)
}

// exchangeASCII 通过 ASCII over TCP 发送并接收一帧（需先有 TCP 连接）。
func (m *Master) exchangeASCII(pdu []byte) (Response, error) {
	conn, err := m.dialTCP()
	if err != nil {
		return Response{}, err
	}
	defer conn.Close()
	frame := BuildASCIIFrame(m.cfg.UnitID, pdu)
	m.recordLog("tx", TransportASCII, pdu, frame)
	if _, err := conn.Write(frame); err != nil {
		return Response{}, fmt.Errorf("write ascii frame: %w", err)
	}
	respFrame, err := ReadASCIIFrame(conn)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return Response{}, fmt.Errorf("ascii connection closed: %w", err)
		}
		return Response{}, fmt.Errorf("read ascii response: %w", err)
	}
	unit, respPDU, err := ParseASCIIFrame(respFrame)
	if err != nil {
		return Response{}, err
	}
	if unit != m.cfg.UnitID {
		return Response{}, fmt.Errorf("unit id mismatch: got %d want %d", unit, m.cfg.UnitID)
	}
	m.recordLog("rx", TransportASCII, respPDU, respFrame)
	return ParseResponsePDU(respPDU)
}

// exchangeSerialRTU 通过串口发送并接收 RTU 帧。
func (m *Master) exchangeSerialRTU(pdu []byte) (Response, error) {
	port, err := OpenSerial(m.cfg.Serial)
	if err != nil {
		return Response{}, err
	}
	defer port.Close()
	frame := BuildRTUFrame(m.cfg.UnitID, pdu)
	m.recordLog("tx", TransportRTU, pdu, frame)
	if _, err := port.Write(frame); err != nil {
		return Response{}, fmt.Errorf("write rtu serial: %w", err)
	}
	respFrame, err := ReadRTUFrame(port, 80*time.Millisecond, 256)
	if err != nil {
		return Response{}, fmt.Errorf("read rtu serial response: %w", err)
	}
	unit, respPDU, err := ParseRTUFrame(respFrame)
	if err != nil {
		return Response{}, err
	}
	if unit != m.cfg.UnitID {
		return Response{}, fmt.Errorf("unit id mismatch: got %d want %d", unit, m.cfg.UnitID)
	}
	m.recordLog("rx", TransportRTU, respPDU, respFrame)
	return ParseResponsePDU(respPDU)
}

// recordLog 记录主站收发日志。
func (m *Master) recordLog(direction, transport string, pdu, raw []byte) {
	if m.logs == nil {
		return
	}
	m.logs.Add(LogEntry{
		Direction: direction,
		Transport: transport,
		UnitID:    m.cfg.UnitID,
		Function:  FunctionOf(pdu),
		Summary:   summaryOfPDU(pdu),
		Raw:       raw,
	})
}
