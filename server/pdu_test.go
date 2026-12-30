package main

import (
	"bytes"
	"testing"
)

// TestParseRequestPDUReadCoils 验证功能码 01 请求（地址 2 字节 + 数量 2 字节）的解析。
func TestParseRequestPDUReadCoils(t *testing.T) {
	req, err := ParseRequestPDU([]byte{0x01, 0x00, 0x0A, 0x00, 0x10})
	if err != nil {
		t.Fatalf("ParseRequestPDU error: %v", err)
	}
	if req.Function != 0x01 || req.Address != 0x000A || req.Quantity != 0x10 {
		t.Fatalf("req = %+v, want func=1 addr=10 qty=16", req)
	}
}

// TestParseRequestPDUReadInputs 验证功能码 02 与 03/04 共用地址+数量格式。
func TestParseRequestPDUReadInputs(t *testing.T) {
	for _, fn := range []byte{0x02, 0x03, 0x04} {
		req, err := ParseRequestPDU([]byte{fn, 0x00, 0x01, 0x00, 0x02})
		if err != nil {
			t.Fatalf("func %#x: error: %v", fn, err)
		}
		if req.Function != fn || req.Address != 1 || req.Quantity != 2 {
			t.Fatalf("func %#x: req = %+v", fn, req)
		}
	}
}

// TestParseRequestPDUWriteSingleCoil 验证功能码 05 的写单线圈请求解析（值 0xFF00 为开）。
func TestParseRequestPDUWriteSingleCoil(t *testing.T) {
	req, err := ParseRequestPDU([]byte{0x05, 0x00, 0x03, 0xFF, 0x00})
	if err != nil {
		t.Fatalf("ParseRequestPDU error: %v", err)
	}
	if req.Function != 0x05 || req.Address != 3 || req.Value != 0xFF00 {
		t.Fatalf("req = %+v", req)
	}
}

// TestParseRequestPDUWriteSingleRegister 验证功能码 06 的写单寄存器请求解析。
func TestParseRequestPDUWriteSingleRegister(t *testing.T) {
	req, err := ParseRequestPDU([]byte{0x06, 0x00, 0x04, 0x12, 0x34})
	if err != nil {
		t.Fatalf("ParseRequestPDU error: %v", err)
	}
	if req.Function != 0x06 || req.Address != 4 || req.Value != 0x1234 {
		t.Fatalf("req = %+v", req)
	}
}

// TestParseRequestPDUWriteMultipleCoils 验证功能码 0F 的写多线圈请求解析。
func TestParseRequestPDUWriteMultipleCoils(t *testing.T) {
	// 写 10 个线圈，位模式：0b00000010, 0b00000001（地址 0x10 起）
	pdu := []byte{0x0F, 0x00, 0x10, 0x00, 0x0A, 0x02, 0x02, 0x01}
	req, err := ParseRequestPDU(pdu)
	if err != nil {
		t.Fatalf("ParseRequestPDU error: %v", err)
	}
	if req.Function != 0x0F || req.Address != 0x10 || req.Quantity != 10 {
		t.Fatalf("req = %+v", req)
	}
	if len(req.Values) != 10 {
		t.Fatalf("values len = %d, want 10", len(req.Values))
	}
	// 低字节第一位对应第一个线圈：byte0=0x02 -> 线圈0=0,1=1,2..7=0；byte1=0x01 -> 线圈8=1,9=0
	want := []bool{false, true, false, false, false, false, false, false, true, false}
	for i, w := range want {
		if req.Bools()[i] != w {
			t.Errorf("coil %d = %v, want %v", i, req.Bools()[i], w)
		}
	}
}

// TestParseRequestPDUWriteMultipleRegisters 验证功能码 10 的写多寄存器请求解析。
func TestParseRequestPDUWriteMultipleRegisters(t *testing.T) {
	pdu := []byte{0x10, 0x00, 0x00, 0x00, 0x02, 0x04, 0x00, 0x0A, 0x00, 0x0B}
	req, err := ParseRequestPDU(pdu)
	if err != nil {
		t.Fatalf("ParseRequestPDU error: %v", err)
	}
	if req.Function != 0x10 || req.Address != 0 || req.Quantity != 2 {
		t.Fatalf("req = %+v", req)
	}
	if len(req.Registers) != 2 || req.Registers[0] != 10 || req.Registers[1] != 11 {
		t.Fatalf("registers = %v", req.Registers)
	}
}

// TestParseRequestPDURejectsMalformed 验证截断 PDU、未知功能码与非法长度返回错误。
func TestParseRequestPDURejectsMalformed(t *testing.T) {
	cases := []struct {
		name string
		pdu  []byte
	}{
		{"empty", []byte{}},
		{"read truncated", []byte{0x03, 0x00, 0x01}},
		{"write single truncated", []byte{0x06, 0x00, 0x01}},
		{"write multiple missing bytecount", []byte{0x10, 0x00, 0x00, 0x00, 0x01}},
		{"write multiple wrong bytecount", []byte{0x10, 0x00, 0x00, 0x00, 0x02, 0x02, 0x00, 0x01}},
		{"unknown function", []byte{0x2B, 0x00, 0x01}},
	}
	for _, tc := range cases {
		if _, err := ParseRequestPDU(tc.pdu); err == nil {
			t.Errorf("%s: ParseRequestPDU(% X) err = nil, want error", tc.name, tc.pdu)
		}
	}
}

// TestValidateRequestQuantityLimits 验证各功能码数量/地址上限与异常码。
func TestValidateRequestQuantityLimits(t *testing.T) {
	cases := []struct {
		name string
		req  Request
		want byte // 0 表示合法；否则为期望异常码
	}{
		{"read coils max 2000", Request{Function: 0x01, Quantity: 2000}, 0},
		{"read coils 2001 -> 03", Request{Function: 0x01, Quantity: 2001}, 0x03},
		{"read coils 0 -> 03", Request{Function: 0x01, Quantity: 0}, 0x03},
		{"read regs max 125", Request{Function: 0x03, Quantity: 125}, 0},
		{"read regs 126 -> 03", Request{Function: 0x03, Quantity: 126}, 0x03},
		{"read inputs max 125", Request{Function: 0x04, Quantity: 125}, 0},
		{"read discrete max 2000", Request{Function: 0x02, Quantity: 2000}, 0},
		{"write multiple coils max 1968", Request{Function: 0x0F, Quantity: 1968}, 0},
		{"write multiple coils 1969 -> 03", Request{Function: 0x0F, Quantity: 1969}, 0x03},
		{"write multiple regs max 123", Request{Function: 0x10, Quantity: 123}, 0},
		{"write multiple regs 124 -> 03", Request{Function: 0x10, Quantity: 124}, 0x03},
		{"write single coil bad value -> 03", Request{Function: 0x05, Address: 1, Value: 0x1234}, 0x03},
		{"unknown func -> 01", Request{Function: 0x2B}, 0x01},
	}
	for _, tc := range cases {
		if got := ValidateRequest(tc.req); got != tc.want {
			t.Errorf("%s: ValidateRequest = %02X, want %02X", tc.name, got, tc.want)
		}
	}
}

// TestBuildReadResponse 验证 01/02 位响应与 03/04 寄存器响应构造（含字节数、位打包）。
func TestBuildReadResponse(t *testing.T) {
	// 03 响应：2 个寄存器 0x1234, 0x5678
	resp := BuildReadRegistersResponse(0x03, []uint16{0x1234, 0x5678})
	want := []byte{0x03, 0x04, 0x12, 0x34, 0x56, 0x78}
	if !bytes.Equal(resp, want) {
		t.Errorf("registers resp = % X, want % X", resp, want)
	}
	// 01 响应：9 个线圈 -> 2 字节，bit7 计入第二字节
	coils := []bool{true, false, true, false, false, false, false, false, true}
	resp = BuildReadCoilsResponse(0x01, coils)
	want = []byte{0x01, 0x02, 0x05, 0x01}
	if !bytes.Equal(resp, want) {
		t.Errorf("coils resp = % X, want % X", resp, want)
	}
}

// TestBuildWriteResponse 验证 05/06 回显与 0F/10 地址+数量响应。
func TestBuildWriteResponse(t *testing.T) {
	if got := BuildWriteSingleResponse(0x05, 3, 0xFF00); !bytes.Equal(got, []byte{0x05, 0x00, 0x03, 0xFF, 0x00}) {
		t.Errorf("05 echo = % X", got)
	}
	if got := BuildWriteSingleResponse(0x06, 4, 0x1234); !bytes.Equal(got, []byte{0x06, 0x00, 0x04, 0x12, 0x34}) {
		t.Errorf("06 echo = % X", got)
	}
	if got := BuildWriteMultipleResponse(0x0F, 0x10, 10); !bytes.Equal(got, []byte{0x0F, 0x00, 0x10, 0x00, 0x0A}) {
		t.Errorf("0F resp = % X", got)
	}
	if got := BuildWriteMultipleResponse(0x10, 0x20, 2); !bytes.Equal(got, []byte{0x10, 0x00, 0x20, 0x00, 0x02}) {
		t.Errorf("10 resp = % X", got)
	}
}

// TestBuildExceptionResponse 验证异常响应为功能码|0x80 + 异常码。
func TestBuildExceptionResponse(t *testing.T) {
	got := BuildExceptionResponse(0x03, 0x02)
	if !bytes.Equal(got, []byte{0x83, 0x02}) {
		t.Errorf("exception = % X, want 83 02", got)
	}
}

// TestParseResponsePDU 验证主站侧响应解析：正常响应与异常响应。
func TestParseResponsePDU(t *testing.T) {
	// 03 正常响应 2 个寄存器
	resp, err := ParseResponsePDU([]byte{0x03, 0x04, 0x00, 0x0A, 0x00, 0x0B})
	if err != nil {
		t.Fatalf("ParseResponsePDU error: %v", err)
	}
	if len(resp.Registers) != 2 || resp.Registers[0] != 10 || resp.Registers[1] != 11 {
		t.Fatalf("registers = %v", resp.Registers)
	}
	if resp.ExceptionCode != 0 {
		t.Fatalf("exception = %02X, want 0", resp.ExceptionCode)
	}
	// 异常响应 83 02
	ex, err := ParseResponsePDU([]byte{0x83, 0x02})
	if err != nil {
		t.Fatalf("ParseResponsePDU(exception) error: %v", err)
	}
	if ex.ExceptionCode != 0x02 {
		t.Fatalf("exception = %02X, want 02", ex.ExceptionCode)
	}
	if ex.IsException() != true {
		t.Fatal("IsException = false, want true")
	}
}

// TestParseResponsePDURejectsMalformed 验证响应截断、字节数不符与异常长度错误。
func TestParseResponsePDURejectsMalformed(t *testing.T) {
	cases := []struct {
		name string
		pdu  []byte
	}{
		{"empty", []byte{}},
		{"exception missing code", []byte{0x83}},
		{"read regs bytecount mismatch", []byte{0x03, 0x04, 0x00, 0x01}},
		{"read regs odd bytecount", []byte{0x03, 0x03, 0x00, 0x01, 0x02}},
		{"unknown func", []byte{0x2B, 0x00, 0x01}},
	}
	for _, tc := range cases {
		if _, err := ParseResponsePDU(tc.pdu); err == nil {
			t.Errorf("%s: ParseResponsePDU(% X) err = nil, want error", tc.name, tc.pdu)
		}
	}
}

// TestBuildRequestPDU 验证主站侧请求 PDU 构造（01/03/05/06/0F/10）。
func TestBuildRequestPDU(t *testing.T) {
	got := BuildReadRequestPDU(0x03, 0x0000, 0x000A)
	want := []byte{0x03, 0x00, 0x00, 0x00, 0x0A}
	if !bytes.Equal(got, want) {
		t.Errorf("read regs req = % X, want % X", got, want)
	}
	if got := BuildReadRequestPDU(0x01, 0x0001, 0x0004); !bytes.Equal(got, []byte{0x01, 0x00, 0x01, 0x00, 0x04}) {
		t.Errorf("read coils req = % X", got)
	}
	if got := BuildWriteSingleCoilRequest(0x0003, true); !bytes.Equal(got, []byte{0x05, 0x00, 0x03, 0xFF, 0x00}) {
		t.Errorf("write coil req = % X", got)
	}
	if got := BuildWriteSingleCoilRequest(0x0003, false); !bytes.Equal(got, []byte{0x05, 0x00, 0x03, 0x00, 0x00}) {
		t.Errorf("write coil off req = % X", got)
	}
	if got := BuildWriteSingleRegisterRequest(0x0004, 0x1234); !bytes.Equal(got, []byte{0x06, 0x00, 0x04, 0x12, 0x34}) {
		t.Errorf("write reg req = % X", got)
	}
	if got := BuildWriteMultipleCoilsRequest(0x0010, []bool{true, false, true}); !bytes.Equal(got, []byte{0x0F, 0x00, 0x10, 0x00, 0x03, 0x01, 0x05}) {
		t.Errorf("write coils req = % X", got)
	}
	if got := BuildWriteMultipleRegistersRequest(0x0000, []uint16{10, 11}); !bytes.Equal(got, []byte{0x10, 0x00, 0x00, 0x00, 0x02, 0x04, 0x00, 0x0A, 0x00, 0x0B}) {
		t.Errorf("write regs req = % X", got)
	}
}

// TestExtractFunction 验证从请求/响应 PDU 取功能码（异常响应保留高位置 1）。
func TestExtractFunction(t *testing.T) {
	if got := FunctionOf([]byte{0x03, 0x00}); got != 0x03 {
		t.Errorf("FunctionOf = %#x, want 0x03", got)
	}
	if got := FunctionOf([]byte{0x83, 0x02}); got != 0x03 {
		t.Errorf("FunctionOf(exception) = %#x, want 0x03", got)
	}
}
