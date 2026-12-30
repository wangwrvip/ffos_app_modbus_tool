package main

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// pdu.go 实现 Modbus PDU 的解析与构造，覆盖功能码 01/02/03/04/05/06/0F/10
// 以及异常响应（功能码 | 0x80 + 异常码）。与传输层无关：PDU 不含地址/单元 ID、
// MBAP 头或 CRC/LRC。

// Modbus 功能码常量。
const (
	FuncReadCoils           byte = 0x01 // 读线圈
	FuncReadDiscreteInputs  byte = 0x02 // 读离散输入
	FuncReadHoldingRegs     byte = 0x03 // 读保持寄存器
	FuncReadInputRegs       byte = 0x04 // 读输入寄存器
	FuncWriteSingleCoil     byte = 0x05 // 写单线圈
	FuncWriteSingleRegister byte = 0x06 // 写单寄存器
	FuncWriteMultipleCoils  byte = 0x0F // 写多线圈
	FuncWriteMultipleRegs   byte = 0x10 // 写多寄存器
)

// Modbus 异常码常量（异常响应中携带）。
const (
	ExcIllegalFunction    byte = 0x01 // 非法功能
	ExcIllegalDataAddress byte = 0x02 // 非法数据地址
	ExcIllegalDataValue   byte = 0x03 // 非法数据值
	ExcSlaveDeviceFailure byte = 0x04 // 从站设备故障
)

// 各功能码的协议数量上限（Modbus 规范）。
const (
	MaxReadCoils          = 2000 // 01/02 单次最多读取位数
	MaxReadRegisters      = 125  // 03/04 单次最多读取寄存器数
	MaxWriteMultipleCoils = 1968 // 0F 单次最多写入位数
	MaxWriteMultipleRegs  = 123  // 10 单次最多写入寄存器数
)

// errInvalidPDU 表示 PDU 长度不足或字段与功能码不匹配。
var errInvalidPDU = errors.New("invalid modbus pdu")

// Request 表示解析后的 Modbus 请求 PDU。
type Request struct {
	Function  byte     // 功能码
	Address   uint16   // 起始地址
	Quantity  uint16   // 数量（位或寄存器）
	Value     uint16   // 05/06 写单值
	Values    []bool   // 0F 写多线圈展开后的位值（长度 = Quantity）
	Registers []uint16 // 10 写多寄存器的值
}

// Bools 返回 0F 写多线圈展开后的位值（低字节低位在前）。
// 返回：长度为 Quantity 的线圈布尔切片；非 0F 请求返回空切片。
func (r Request) Bools() []bool {
	return r.Values
}

// Response 表示解析后的 Modbus 响应 PDU。
type Response struct {
	Function      byte     // 功能码（异常响应已去掉高位）
	ExceptionCode byte     // 非 0 表示异常响应及异常码
	Values        []byte   // 01/02 读响应的原始位字节
	Registers     []uint16 // 03/04 读响应的寄存器值
	Value         uint16   // 05/06 写响应的回显值
}

// IsException 返回响应是否为异常响应。
func (r Response) IsException() bool { return r.ExceptionCode != 0 }

// FunctionOf 从 PDU 中取功能码；异常响应去掉高位（例如 0x83 -> 0x03）。
// 参数：pdu —— 请求或响应 PDU
// 返回：功能码；pdu 为空时返回 0
func FunctionOf(pdu []byte) byte {
	if len(pdu) == 0 {
		return 0
	}
	if pdu[0]&0x80 != 0 {
		return pdu[0] & 0x7F
	}
	return pdu[0]
}

// ParseRequestPDU 解析主站发来的请求 PDU。
// 参数：pdu —— 请求 PDU（地址+数量；写单/写多为对应数据）
// 返回：解析后的 Request；长度不足、字节数不符或功能码未知时返回错误
func ParseRequestPDU(pdu []byte) (Request, error) {
	if len(pdu) < 2 {
		return Request{}, fmt.Errorf("%w: too short", errInvalidPDU)
	}
	req := Request{Function: pdu[0]}
	switch req.Function {
	case FuncReadCoils, FuncReadDiscreteInputs, FuncReadHoldingRegs, FuncReadInputRegs:
		if len(pdu) != 5 {
			return Request{}, fmt.Errorf("%w: read request length %d", errInvalidPDU, len(pdu))
		}
		req.Address = binary.BigEndian.Uint16(pdu[1:3])
		req.Quantity = binary.BigEndian.Uint16(pdu[3:5])
	case FuncWriteSingleCoil, FuncWriteSingleRegister:
		if len(pdu) != 5 {
			return Request{}, fmt.Errorf("%w: write single length %d", errInvalidPDU, len(pdu))
		}
		req.Address = binary.BigEndian.Uint16(pdu[1:3])
		req.Value = binary.BigEndian.Uint16(pdu[3:5])
	case FuncWriteMultipleCoils, FuncWriteMultipleRegs:
		if len(pdu) < 6 {
			return Request{}, fmt.Errorf("%w: write multiple too short", errInvalidPDU)
		}
		req.Address = binary.BigEndian.Uint16(pdu[1:3])
		req.Quantity = binary.BigEndian.Uint16(pdu[3:5])
		byteCount := int(pdu[5])
		if len(pdu) != 6+byteCount {
			return Request{}, fmt.Errorf("%w: byte count %d vs len %d", errInvalidPDU, byteCount, len(pdu))
		}
		data := pdu[6:]
		if req.Function == FuncWriteMultipleCoils {
			// 位数量对应字节数必须一致：ceil(qty/8)
			wantBytes := (int(req.Quantity) + 7) / 8
			if byteCount != wantBytes {
				return Request{}, fmt.Errorf("%w: coils byte count %d, want %d", errInvalidPDU, byteCount, wantBytes)
			}
			req.Values = make([]bool, req.Quantity)
			for i := uint16(0); i < req.Quantity; i++ {
				req.Values[i] = data[i/8]&(1<<(i%8)) != 0
			}
		} else {
			if byteCount != int(req.Quantity)*2 || byteCount%2 != 0 {
				return Request{}, fmt.Errorf("%w: registers byte count %d, want %d", errInvalidPDU, byteCount, int(req.Quantity)*2)
			}
			req.Registers = make([]uint16, 0, req.Quantity)
			for i := 0; i < byteCount; i += 2 {
				req.Registers = append(req.Registers, binary.BigEndian.Uint16(data[i:i+2]))
			}
		}
	default:
		return Request{}, fmt.Errorf("%w: unsupported function %#x", errInvalidPDU, req.Function)
	}
	return req, nil
}

// ValidateRequest 校验请求的数量与值是否在协议允许范围。
// 参数：req —— 解析后的请求
// 返回：0 表示合法；否则返回应回的异常码（01 非法功能 / 02 非法数据地址 / 03 非法数据值）
func ValidateRequest(req Request) byte {
	switch req.Function {
	case FuncReadCoils, FuncReadDiscreteInputs:
		if req.Quantity == 0 || req.Quantity > MaxReadCoils {
			return ExcIllegalDataValue
		}
	case FuncReadHoldingRegs, FuncReadInputRegs:
		if req.Quantity == 0 || req.Quantity > MaxReadRegisters {
			return ExcIllegalDataValue
		}
	case FuncWriteSingleCoil:
		// 05 只允许 0xFF00（开）或 0x0000（关）
		if req.Value != 0xFF00 && req.Value != 0x0000 {
			return ExcIllegalDataValue
		}
	case FuncWriteSingleRegister:
		// 任何 16 位值都合法
	case FuncWriteMultipleCoils:
		if req.Quantity == 0 || req.Quantity > MaxWriteMultipleCoils {
			return ExcIllegalDataValue
		}
		if req.Values != nil && len(req.Values) != int(req.Quantity) {
			return ExcIllegalDataValue
		}
	case FuncWriteMultipleRegs:
		if req.Quantity == 0 || req.Quantity > MaxWriteMultipleRegs {
			return ExcIllegalDataValue
		}
		if req.Registers != nil && len(req.Registers) != int(req.Quantity) {
			return ExcIllegalDataValue
		}
	default:
		return ExcIllegalFunction
	}
	return 0
}

// BuildReadRequestPDU 构造 01/02/03/04 的读请求 PDU。
// 参数：function —— 功能码（01/02/03/04）；address —— 起始地址；quantity —— 数量
// 返回：请求 PDU 字节
func BuildReadRequestPDU(function byte, address, quantity uint16) []byte {
	pdu := make([]byte, 5)
	pdu[0] = function
	binary.BigEndian.PutUint16(pdu[1:3], address)
	binary.BigEndian.PutUint16(pdu[3:5], quantity)
	return pdu
}

// BuildWriteSingleCoilRequest 构造 05 写单线圈请求 PDU（开=0xFF00，关=0x0000）。
func BuildWriteSingleCoilRequest(address uint16, on bool) []byte {
	value := uint16(0x0000)
	if on {
		value = 0xFF00
	}
	return buildWriteSinglePDU(FuncWriteSingleCoil, address, value)
}

// BuildWriteSingleRegisterRequest 构造 06 写单寄存器请求 PDU。
func BuildWriteSingleRegisterRequest(address, value uint16) []byte {
	return buildWriteSinglePDU(FuncWriteSingleRegister, address, value)
}

// buildWriteSinglePDU 构造 05/06 共用的「功能码 + 地址 + 值」5 字节 PDU。
func buildWriteSinglePDU(function byte, address, value uint16) []byte {
	pdu := make([]byte, 5)
	pdu[0] = function
	binary.BigEndian.PutUint16(pdu[1:3], address)
	binary.BigEndian.PutUint16(pdu[3:5], value)
	return pdu
}

// BuildWriteMultipleCoilsRequest 构造 0F 写多线圈请求 PDU。
// 参数：address —— 起始地址；coils —— 线圈值（按顺序打包，低字节低位在前）
func BuildWriteMultipleCoilsRequest(address uint16, coils []bool) []byte {
	byteCount := (len(coils) + 7) / 8
	pdu := make([]byte, 6+byteCount)
	pdu[0] = FuncWriteMultipleCoils
	binary.BigEndian.PutUint16(pdu[1:3], address)
	binary.BigEndian.PutUint16(pdu[3:5], uint16(len(coils)))
	pdu[5] = byte(byteCount)
	for i, c := range coils {
		if c {
			pdu[6+i/8] |= 1 << (i % 8)
		}
	}
	return pdu
}

// BuildWriteMultipleRegistersRequest 构造 10 写多寄存器请求 PDU。
func BuildWriteMultipleRegistersRequest(address uint16, registers []uint16) []byte {
	byteCount := len(registers) * 2
	pdu := make([]byte, 6+byteCount)
	pdu[0] = FuncWriteMultipleRegs
	binary.BigEndian.PutUint16(pdu[1:3], address)
	binary.BigEndian.PutUint16(pdu[3:5], uint16(len(registers)))
	pdu[5] = byte(byteCount)
	for i, r := range registers {
		binary.BigEndian.PutUint16(pdu[6+i*2:], r)
	}
	return pdu
}

// BuildReadRegistersResponse 构造 03/04 读寄存器响应 PDU（字节数 + 大端寄存器值）。
// 参数：function —— 03 或 04；registers —— 读到的寄存器值
func BuildReadRegistersResponse(function byte, registers []uint16) []byte {
	pdu := make([]byte, 2+len(registers)*2)
	pdu[0] = function
	pdu[1] = byte(len(registers) * 2)
	for i, r := range registers {
		binary.BigEndian.PutUint16(pdu[2+i*2:], r)
	}
	return pdu
}

// BuildReadCoilsResponse 构造 01/02 读位响应 PDU（字节数 + 按位打包）。
// 参数：function —— 01 或 02；bits —— 位值列表
func BuildReadCoilsResponse(function byte, bits []bool) []byte {
	byteCount := (len(bits) + 7) / 8
	pdu := make([]byte, 2+byteCount)
	pdu[0] = function
	pdu[1] = byte(byteCount)
	for i, b := range bits {
		if b {
			pdu[2+i/8] |= 1 << (i % 8)
		}
	}
	return pdu
}

// BuildWriteSingleResponse 构造 05/06 写单响应 PDU（原样回显地址与值）。
func BuildWriteSingleResponse(function byte, address, value uint16) []byte {
	return buildWriteSinglePDU(function, address, value)
}

// BuildWriteMultipleResponse 构造 0F/10 写多响应 PDU（回显起始地址与数量）。
func BuildWriteMultipleResponse(function byte, address, quantity uint16) []byte {
	pdu := make([]byte, 5)
	pdu[0] = function
	binary.BigEndian.PutUint16(pdu[1:3], address)
	binary.BigEndian.PutUint16(pdu[3:5], quantity)
	return pdu
}

// BuildExceptionResponse 构造异常响应 PDU：功能码 | 0x80 后跟异常码。
// 参数：function —— 原功能码；code —— 异常码（01~04）
func BuildExceptionResponse(function, code byte) []byte {
	return []byte{function | 0x80, code}
}

// ParseResponsePDU 解析从站返回的响应 PDU（主站侧使用）。
// 参数：pdu —— 响应 PDU
// 返回：解析后的 Response；长度不足、字节数不符或功能码未知时返回错误
func ParseResponsePDU(pdu []byte) (Response, error) {
	if len(pdu) < 2 {
		return Response{}, fmt.Errorf("%w: response too short", errInvalidPDU)
	}
	if pdu[0]&0x80 != 0 {
		return Response{Function: pdu[0] & 0x7F, ExceptionCode: pdu[1]}, nil
	}
	resp := Response{Function: pdu[0]}
	switch resp.Function {
	case FuncReadCoils, FuncReadDiscreteInputs:
		if len(pdu) < 2 {
			return Response{}, fmt.Errorf("%w: read bits response short", errInvalidPDU)
		}
		byteCount := int(pdu[1])
		if len(pdu) != 2+byteCount || byteCount == 0 {
			return Response{}, fmt.Errorf("%w: read bits byte count %d vs len %d", errInvalidPDU, byteCount, len(pdu))
		}
		resp.Values = append([]byte(nil), pdu[2:]...)
	case FuncReadHoldingRegs, FuncReadInputRegs:
		byteCount := int(pdu[1])
		if byteCount == 0 || byteCount%2 != 0 || len(pdu) != 2+byteCount {
			return Response{}, fmt.Errorf("%w: read regs byte count %d vs len %d", errInvalidPDU, byteCount, len(pdu))
		}
		resp.Registers = make([]uint16, 0, byteCount/2)
		for i := 2; i < 2+byteCount; i += 2 {
			resp.Registers = append(resp.Registers, binary.BigEndian.Uint16(pdu[i:i+2]))
		}
	case FuncWriteSingleCoil, FuncWriteSingleRegister:
		if len(pdu) != 5 {
			return Response{}, fmt.Errorf("%w: write single response length %d", errInvalidPDU, len(pdu))
		}
		resp.Value = binary.BigEndian.Uint16(pdu[3:5])
	case FuncWriteMultipleCoils, FuncWriteMultipleRegs:
		if len(pdu) != 5 {
			return Response{}, fmt.Errorf("%w: write multiple response length %d", errInvalidPDU, len(pdu))
		}
	default:
		return Response{}, fmt.Errorf("%w: unsupported response function %#x", errInvalidPDU, resp.Function)
	}
	return resp, nil
}
