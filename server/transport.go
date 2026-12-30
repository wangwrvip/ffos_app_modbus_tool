package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// transport.go 实现 Modbus 三种传输方式的帧编解码与分帧读取：
//   - Modbus TCP：7 字节 MBAP 头（事务 ID、协议 ID、长度、单元 ID）+ PDU
//   - Modbus RTU：单元 ID + PDU + 2 字节 CRC16（低字节在前）
//   - Modbus ASCII：':' + 十六进制字符 + LRC + CRLF
// 均只依赖标准库，不涉及串口打开（见 serial.go）。

// 协议常量。
const (
	mbapHeaderLen = 7   // MBAP 头长度（字节）
	maxMBAPLength = 254 // 单帧最大长度（MBAP Length 字段上限）
)

// MBAPHeader 是 Modbus TCP 的 7 字节头。
type MBAPHeader struct {
	TxID       uint16 // 事务标识（由主站生成、从站原样回显）
	ProtocolID uint16 // 协议标识，固定 0x0000
	Length     uint16 // 后续字节数（单元 ID 1 字节 + PDU）
	UnitID     byte   // 单元 ID / 从站地址
}

// errInvalidFrame 表示帧格式非法（长度、协议 ID、CRC/LRC 等校验失败）。
var errInvalidFrame = errors.New("invalid modbus frame")

// BuildMBAPFrame 构造 Modbus TCP 帧：MBAP 头 + PDU。
// 参数：txID —— 事务 ID；unitID —— 单元 ID；pdu —— 协议数据单元
// 返回：完整帧字节
func BuildMBAPFrame(txID uint16, unitID byte, pdu []byte) []byte {
	out := make([]byte, mbapHeaderLen+len(pdu))
	out[0] = byte(txID >> 8)
	out[1] = byte(txID)
	out[2] = 0
	out[3] = 0
	length := uint16(len(pdu) + 1)
	out[4] = byte(length >> 8)
	out[5] = byte(length)
	out[6] = unitID
	copy(out[mbapHeaderLen:], pdu)
	return out
}

// ParseMBAPHeader 解析 7 字节 MBAP 头并校验协议 ID 与长度字段范围。
// 参数：hdr —— 7 字节头
// 返回：解析后的 MBAPHeader；长度不足、协议 ID 非 0、长度越界时返回错误
func ParseMBAPHeader(hdr []byte) (MBAPHeader, error) {
	if len(hdr) < mbapHeaderLen {
		return MBAPHeader{}, fmt.Errorf("%w: mbap header too short (%d)", errInvalidFrame, len(hdr))
	}
	h := MBAPHeader{
		TxID:       uint16(hdr[0])<<8 | uint16(hdr[1]),
		ProtocolID: uint16(hdr[2])<<8 | uint16(hdr[3]),
		Length:     uint16(hdr[4])<<8 | uint16(hdr[5]),
		UnitID:     hdr[6],
	}
	if h.ProtocolID != 0 {
		return MBAPHeader{}, fmt.Errorf("%w: protocol id %#x", errInvalidFrame, h.ProtocolID)
	}
	// Length 至少包含单元 ID（1 字节）与 1 字节功能码，最大不超过上限
	if h.Length < 2 || h.Length > maxMBAPLength {
		return MBAPHeader{}, fmt.Errorf("%w: mbap length %d", errInvalidFrame, h.Length)
	}
	return h, nil
}

// ReadMBAPFrame 从 r 读取一个完整 Modbus TCP 帧（含 7 字节头）。
// 参数：r —— 字节流
// 返回：完整帧字节；流结束返回 io.EOF；读到的头非法返回 errInvalidFrame
func ReadMBAPFrame(r io.Reader) ([]byte, error) {
	hdr := make([]byte, mbapHeaderLen)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return nil, err
	}
	h, err := ParseMBAPHeader(hdr)
	if err != nil {
		return nil, err
	}
	// Length 已包含 UnitID（1 字节），剩余读取 Length-1 字节 PDU
	rest := make([]byte, int(h.Length)-1)
	if _, err := io.ReadFull(r, rest); err != nil {
		return nil, err
	}
	frame := make([]byte, 0, len(hdr)+len(rest))
	frame = append(frame, hdr...)
	frame = append(frame, rest...)
	return frame, nil
}

// BuildRTUFrame 构造 RTU 帧：单元 ID + PDU + CRC16（低字节在前）。
// 参数：unitID —— 单元 ID；pdu —— 协议数据单元
// 返回：完整 RTU 帧
func BuildRTUFrame(unitID byte, pdu []byte) []byte {
	out := make([]byte, 0, 1+len(pdu)+2)
	out = append(out, unitID)
	out = append(out, pdu...)
	return AppendCRC(out)
}

// ParseRTUFrame 解析完整 RTU 帧并校验 CRC16。
// 参数：frame —— 完整 RTU 帧
// 返回：单元 ID 与 PDU；长度不足或 CRC 错误返回错误
func ParseRTUFrame(frame []byte) (byte, []byte, error) {
	if len(frame) < 4 {
		return 0, nil, fmt.Errorf("%w: rtu frame too short (%d)", errInvalidFrame, len(frame))
	}
	if !CheckCRC(frame) {
		return 0, nil, fmt.Errorf("%w: rtu crc mismatch", errInvalidFrame)
	}
	return frame[0], append([]byte(nil), frame[1:len(frame)-2]...), nil
}

// deadlineReader 是支持设置读取截止时间的读取器（net.Conn 与 SerialPort 实现）。
// ReadRTUFrame 用它实现「字节间空闲超时即帧结束」，避免 goroutine 泄漏与并发争读。
type deadlineReader interface {
	io.Reader
	SetReadDeadline(t time.Time) error
}

// isTimeoutError 判断错误是否为读取超时（net.Conn 与串口超时）。
func isTimeoutError(err error) bool {
	var ne interface{ Timeout() bool }
	if errors.As(err, &ne) {
		return ne.Timeout()
	}
	return false
}

// ReadRTUFrame 从 r 读取一个 RTU 帧。
// 读取策略：读到首个字节后，字节间空闲超过 timeout 视为帧结束；最后校验 CRC16。
// 支持 SetReadDeadline 的读取器（net.Conn、SerialPort）按其空闲超时读；
// 其余读取器（如 bytes.Reader）直接读到 EOF 为止。空流返回 io.EOF。
// 参数：r —— 字节流；timeout —— 帧内空闲超时；maxLen —— 单帧最大长度
func ReadRTUFrame(r io.Reader, timeout time.Duration, maxLen int) ([]byte, error) {
	if maxLen <= 0 {
		maxLen = 256
	}
	dr, hasDeadline := r.(deadlineReader)
	// 读首字节（支持截止时间的读取器先设超时，避免永久阻塞）
	if hasDeadline {
		_ = dr.SetReadDeadline(time.Now().Add(timeout))
	}
	first := make([]byte, 1)
	n, err := r.Read(first)
	if n == 0 {
		if err != nil {
			return nil, err
		}
		return nil, io.EOF
	}
	frame := append([]byte(nil), first[:n]...)
	// 继续读取，直到达到 maxLen、对端关闭（EOF）或空闲超时（帧结束）。
	for len(frame) < maxLen {
		if hasDeadline {
			_ = dr.SetReadDeadline(time.Now().Add(timeout))
		}
		buf := make([]byte, maxLen-len(frame))
		n, err := r.Read(buf)
		if n > 0 {
			frame = append(frame, buf[:n]...)
			if err != nil && err != io.EOF {
				return nil, err
			}
			if err == io.EOF {
				break
			}
			continue
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			if hasDeadline && isTimeoutError(err) {
				break
			}
			return nil, err
		}
	}
	if len(frame) == 0 {
		return nil, io.EOF
	}
	if !CheckCRC(frame) {
		return nil, fmt.Errorf("%w: rtu crc mismatch (% X)", errInvalidFrame, frame)
	}
	return frame, nil
}

// BuildASCIIFrame 构造 Modbus ASCII 帧：
// ':' + 单元ID + PDU + LRC 的大写十六进制字符 + "\r\n"。
// 参数：unitID —— 单元 ID；pdu —— 协议数据单元
// 返回：ASCII 帧字节
func BuildASCIIFrame(unitID byte, pdu []byte) []byte {
	body := make([]byte, 0, 1+len(pdu)+1)
	body = append(body, unitID)
	body = append(body, pdu...)
	body = append(body, LRC(body))
	hexStr := strings.ToUpper(hex.EncodeToString(body))
	return []byte(":" + hexStr + "\r\n")
}

// ParseASCIIFrame 解析一个 ASCII 帧（必须含前导 ':' 与结尾 CRLF）并校验 LRC。
// 参数：frame —— ASCII 帧字节
// 返回：单元 ID 与 PDU；格式非法、十六进制非法或 LRC 错误返回错误
func ParseASCIIFrame(frame []byte) (byte, []byte, error) {
	if len(frame) < 3 || frame[0] != ':' {
		return 0, nil, fmt.Errorf("%w: ascii frame must start with ':'", errInvalidFrame)
	}
	if !bytes.HasSuffix(frame, []byte("\r\n")) {
		return 0, nil, fmt.Errorf("%w: ascii frame must end with CRLF", errInvalidFrame)
	}
	payload := frame[1 : len(frame)-2]
	if len(payload)%2 != 0 || len(payload) < 4 {
		return 0, nil, fmt.Errorf("%w: ascii payload length %d", errInvalidFrame, len(payload))
	}
	raw, err := hex.DecodeString(string(payload))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: ascii hex decode: %v", errInvalidFrame, err)
	}
	if !CheckLRC(raw) {
		return 0, nil, fmt.Errorf("%w: ascii lrc mismatch", errInvalidFrame)
	}
	return raw[0], append([]byte(nil), raw[1:len(raw)-1]...), nil
}

// ReadASCIIFrame 从 r 读取一个以 ':' 开头、CRLF 结尾的 ASCII 帧。
// 冒号前的噪声字节会被丢弃；遇到 EOF 时返回已读部分或 io.EOF。
// 参数：r —— 字节流
// 返回：完整 ASCII 帧（含前导 ':' 与结尾 CRLF）；流结束且无完整帧返回 io.EOF
func ReadASCIIFrame(r io.Reader) ([]byte, error) {
	var frame []byte
	started := false
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			b := buf[0]
			if !started {
				if b == ':' {
					started = true
					frame = append(frame, b)
				}
			} else {
				frame = append(frame, b)
				if bytes.HasSuffix(frame, []byte("\r\n")) {
					return frame, nil
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				if len(frame) > 0 {
					return frame, nil
				}
				return nil, io.EOF
			}
			return nil, err
		}
	}
}
