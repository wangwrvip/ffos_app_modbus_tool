package main

// crc.go 提供 Modbus RTU 使用的 CRC16 校验与 Modbus ASCII 使用的 LRC 校验。
// 纯函数实现，不依赖任何第三方库，便于在 amd64/arm64 上无 cgo 交叉编译。

// CRC16Modbus 计算 Modbus RTU 帧的 CRC16 校验值。
// 参数：data —— 需要校验的帧数据（地址 + PDU）
// 返回：uint16，低字节在前发送（与 AppendCRC 的字节序一致）
func CRC16Modbus(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

// AppendCRC 返回在 data 末尾追加 CRC16（低字节在前）后的新切片，不修改原切片。
// 参数：data —— 地址 + PDU 字节
// 返回：带 CRC 的完整 RTU 帧
func AppendCRC(data []byte) []byte {
	crc := CRC16Modbus(data)
	out := make([]byte, 0, len(data)+2)
	out = append(out, data...)
	out = append(out, byte(crc), byte(crc>>8))
	return out
}

// CheckCRC 校验完整 RTU 帧（数据 + 末尾 2 字节 CRC）是否合法。
// 参数：frame —— 完整 RTU 帧
// 返回：true 表示长度足够且 CRC 正确
func CheckCRC(frame []byte) bool {
	if len(frame) < 3 {
		return false
	}
	data := frame[:len(frame)-2]
	want := CRC16Modbus(data)
	got := uint16(frame[len(frame)-2]) | uint16(frame[len(frame)-1])<<8
	return want == got
}

// LRC 计算 Modbus ASCII 帧的纵向冗余校验（字节和取反加一）。
// 参数：data —— 地址 + PDU 字节
// 返回：1 字节 LRC
func LRC(data []byte) byte {
	var sum byte
	for _, b := range data {
		sum += b
	}
	return byte(-int16(sum))
}

// CheckLRC 校验 ASCII 帧（数据 + 末尾 1 字节 LRC）是否合法。
// 参数：frame —— 地址 + PDU + LRC
// 返回：true 表示长度足够且 LRC 正确
func CheckLRC(frame []byte) bool {
	if len(frame) < 2 {
		return false
	}
	return LRC(frame[:len(frame)-1]) == frame[len(frame)-1]
}
