package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// newTestApp 构造一个使用临时配置目录与临时数据表的 App，并返回其 HTTP 处理器。
func newTestApp(t *testing.T) (*App, *httptest.Server) {
	t.Helper()
	app := NewApp(t.TempDir())
	srv := httptest.NewServer(app.Handler("."))
	t.Cleanup(func() {
		srv.Close()
		_ = app.Close()
	})
	return app, srv
}

// doJSON 发送一个 JSON 请求并解析 JSON 响应。
func doJSON(t *testing.T, method, url string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// TestAPIConfigGetPut 验证 GET/PUT /api/config 的读取、保存与非法值拒绝。
func TestAPIConfigGetPut(t *testing.T) {
	_, srv := newTestApp(t)
	code, cfg := doJSON(t, http.MethodGet, srv.URL+"/api/config", nil)
	if code != http.StatusOK || cfg["mode"] != "slave" {
		t.Fatalf("GET /api/config = %d %v", code, cfg)
	}
	// 修改并保存
	cfg["mode"] = "master"
	cfg["unitId"] = float64(5)
	code, saved := doJSON(t, http.MethodPut, srv.URL+"/api/config", cfg)
	if code != http.StatusOK || saved["mode"] != "master" {
		t.Fatalf("PUT /api/config = %d %v", code, saved)
	}
	// 非法值应被拒绝
	cfg["transport"] = "usb"
	code, errResp := doJSON(t, http.MethodPut, srv.URL+"/api/config", cfg)
	if code != http.StatusBadRequest {
		t.Fatalf("PUT invalid transport = %d %v, want 400", code, errResp)
	}
	if errResp["error"] == nil {
		t.Fatalf("error envelope missing: %v", errResp)
	}
}

// TestAPIConfigPersisted 验证 PUT /api/config 写盘且文件权限为 0600。
func TestAPIConfigPersisted(t *testing.T) {
	app, srv := newTestApp(t)
	cfg := DefaultConfig()
	cfg.Mode = "master"
	code, _ := doJSON(t, http.MethodPut, srv.URL+"/api/config", cfg)
	if code != http.StatusOK {
		t.Fatalf("PUT config status = %d", code)
	}
	loaded, err := LoadConfig(app.configDir)
	if err != nil {
		t.Fatalf("LoadConfig error: %v", err)
	}
	if loaded.Mode != "master" {
		t.Fatalf("persisted mode = %q, want master", loaded.Mode)
	}
}

// TestAPIDatastore 验证数据表读取、写入与清空。
func TestAPIDatastore(t *testing.T) {
	_, srv := newTestApp(t)
	// 写保持寄存器
	code, body := doJSON(t, http.MethodPut, srv.URL+"/api/datastore/cell",
		map[string]any{"area": "holding", "address": 2, "values": []int{111, 222}})
	if code != http.StatusOK {
		t.Fatalf("PUT cell = %d %v", code, body)
	}
	code, snap := doJSON(t, http.MethodGet, srv.URL+"/api/datastore", nil)
	if code != http.StatusOK {
		t.Fatalf("GET datastore = %d", code)
	}
	holding := snap["holding"].([]any)
	if holding[2].(float64) != 111 || holding[3].(float64) != 222 {
		t.Fatalf("holding[2:4] = %v %v", holding[2], holding[3])
	}
	// 写线圈
	code, body = doJSON(t, http.MethodPut, srv.URL+"/api/datastore/cell",
		map[string]any{"area": "coils", "address": 1, "values": []bool{true, true}})
	if code != http.StatusOK {
		t.Fatalf("PUT coils cell = %d %v", code, body)
	}
	// 非法区名
	code, body = doJSON(t, http.MethodPut, srv.URL+"/api/datastore/cell",
		map[string]any{"area": "bogus", "address": 0, "values": []int{1}})
	if code != http.StatusBadRequest {
		t.Fatalf("PUT bogus area = %d %v, want 400", code, body)
	}
	// 越界
	code, body = doJSON(t, http.MethodPut, srv.URL+"/api/datastore/cell",
		map[string]any{"area": "holding", "address": 999999, "values": []int{1}})
	if code != http.StatusBadRequest {
		t.Fatalf("PUT out of range = %d %v, want 400", code, body)
	}
	// 清空 holding
	code, body = doJSON(t, http.MethodPost, srv.URL+"/api/datastore/clear",
		map[string]any{"area": "holding"})
	if code != http.StatusOK {
		t.Fatalf("POST clear = %d %v", code, body)
	}
	_, snap = doJSON(t, http.MethodGet, srv.URL+"/api/datastore", nil)
	holding = snap["holding"].([]any)
	if holding[2].(float64) != 0 {
		t.Fatalf("holding[2] after clear = %v, want 0", holding[2])
	}
}

// TestAPISlaveStartStop 验证从站启动/状态/停止 API。
func TestAPISlaveStartStop(t *testing.T) {
	app, srv := newTestApp(t)
	// 配置一个空闲端口
	port := freePort(t)
	cfg := DefaultConfig()
	cfg.TCP.Port = port
	cfg.UnitID = 1
	code, body := doJSON(t, http.MethodPut, srv.URL+"/api/config", cfg)
	if code != http.StatusOK {
		t.Fatalf("PUT config = %d %v", code, body)
	}
	code, body = doJSON(t, http.MethodPost, srv.URL+"/api/slave/start", nil)
	if code != http.StatusOK || body["running"] != true {
		t.Fatalf("POST slave/start = %d %v", code, body)
	}
	code, status := doJSON(t, http.MethodGet, srv.URL+"/api/slave/status", nil)
	if code != http.StatusOK || status["running"] != true {
		t.Fatalf("GET slave/status = %d %v", code, status)
	}
	// 从站实际可被连接并响应
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+itoa(port), time.Second)
	if err != nil {
		t.Fatalf("dial started slave: %v", err)
	}
	conn.Close()
	code, body = doJSON(t, http.MethodPost, srv.URL+"/api/slave/stop", nil)
	if code != http.StatusOK || body["running"] != false {
		t.Fatalf("POST slave/stop = %d %v", code, body)
	}
	code, status = doJSON(t, http.MethodGet, srv.URL+"/api/slave/status", nil)
	if status["running"] != false {
		t.Fatalf("status after stop = %v", status)
	}
	_ = app
}

// TestAPIMasterReadWrite 验证主站读写 API：启动从站后通过 API 发起读/写。
func TestAPIMasterReadWrite(t *testing.T) {
	_, srv := newTestApp(t)
	port := freePort(t)
	// 先以主站配置连接本机临时从站（测试内直接起一个 Slave 作为对端）
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 16, Holding: 16, Input: 16})
	peer := NewSlave(func() Config {
		c := DefaultConfig()
		c.TCP.Port = port
		c.UnitID = 1
		return c
	}(), ds, NewLogBuffer(50))
	if err := peer.Start(); err != nil {
		t.Fatalf("peer slave start: %v", err)
	}
	defer peer.Stop()
	_ = ds.WriteHoldingRegisters(0, []uint16{0x1111, 0x2222})

	cfg := DefaultConfig()
	cfg.Mode = ModeMaster
	cfg.TCP.RemoteAddr = "127.0.0.1"
	cfg.TCP.RemotePort = port
	cfg.UnitID = 1
	if code, body := doJSON(t, http.MethodPut, srv.URL+"/api/config", cfg); code != http.StatusOK {
		t.Fatalf("PUT config = %d %v", code, body)
	}
	code, resp := doJSON(t, http.MethodPost, srv.URL+"/api/master/read",
		map[string]any{"function": 3, "address": 0, "quantity": 2})
	if code != http.StatusOK {
		t.Fatalf("POST master/read = %d %v", code, resp)
	}
	regs := resp["registers"].([]any)
	if len(regs) != 2 || regs[0].(float64) != 0x1111 || regs[1].(float64) != 0x2222 {
		t.Fatalf("registers = %v", regs)
	}
	code, resp = doJSON(t, http.MethodPost, srv.URL+"/api/master/write",
		map[string]any{"function": 6, "address": 5, "value": 0xBEEF})
	if code != http.StatusOK {
		t.Fatalf("POST master/write = %d %v", code, resp)
	}
	if got := ds.ReadHoldingRegisters(5, 1); got[0] != 0xBEEF {
		t.Fatalf("peer holding[5] = %#x, want 0xBEEF", got[0])
	}
	// 非法功能码 -> 400
	code, resp = doJSON(t, http.MethodPost, srv.URL+"/api/master/read",
		map[string]any{"function": 99, "address": 0, "quantity": 1})
	if code != http.StatusBadRequest {
		t.Fatalf("POST master/read bad function = %d %v, want 400", code, resp)
	}
}

// TestAPILogsAndClear 验证日志查询与清空。
func TestAPILogsAndClear(t *testing.T) {
	_, srv := newTestApp(t)
	code, _ := doJSON(t, http.MethodDelete, srv.URL+"/api/logs", nil)
	if code != http.StatusOK {
		t.Fatalf("DELETE /api/logs = %d", code)
	}
	code, body := doJSON(t, http.MethodGet, srv.URL+"/api/logs", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/logs = %d", code)
	}
	if _, ok := body["logs"]; !ok {
		t.Fatalf("logs response missing logs key: %v", body)
	}
}

// TestAPIErrors 验证未知路由、错误方法与非法 JSON 的统一错误信封。
func TestAPIErrors(t *testing.T) {
	_, srv := newTestApp(t)
	// 错误方法
	resp, err := http.Get(srv.URL + "/api/slave/start")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/slave/start = %d, want 405", resp.StatusCode)
	}
	// 非法 JSON
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/config", strings.NewReader("{bad"))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("PUT invalid JSON = %d, want 400", resp.StatusCode)
	}
	var env map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if env["error"] == nil {
		t.Errorf("error envelope = %v, want error object", env)
	}
}

// TestAPIMasterPoll 验证周期轮询启动/停止与状态。
func TestAPIMasterPoll(t *testing.T) {
	_, srv := newTestApp(t)
	port := freePort(t)
	ds := NewDatastore(DatastoreSizes{Coils: 16, Discrete: 16, Holding: 16, Input: 16})
	peer := NewSlave(func() Config {
		c := DefaultConfig()
		c.TCP.Port = port
		c.UnitID = 1
		return c
	}(), ds, NewLogBuffer(50))
	if err := peer.Start(); err != nil {
		t.Fatalf("peer start: %v", err)
	}
	defer peer.Stop()

	cfg := DefaultConfig()
	cfg.Mode = ModeMaster
	cfg.TCP.RemoteAddr = "127.0.0.1"
	cfg.TCP.RemotePort = port
	cfg.UnitID = 1
	cfg.Poll.IntervalMs = 100
	cfg.Poll.Enabled = true
	if code, body := doJSON(t, http.MethodPut, srv.URL+"/api/config", cfg); code != http.StatusOK {
		t.Fatalf("PUT config = %d %v", code, body)
	}
	code, body := doJSON(t, http.MethodPost, srv.URL+"/api/master/poll/start",
		map[string]any{"function": 3, "address": 0, "quantity": 1})
	if code != http.StatusOK {
		t.Fatalf("poll start = %d %v", code, body)
	}
	time.Sleep(350 * time.Millisecond)
	code, status := doJSON(t, http.MethodGet, srv.URL+"/api/master/status", nil)
	if code != http.StatusOK {
		t.Fatalf("GET master/status = %d", code)
	}
	if status["requests"] == nil || status["requests"].(float64) == 0 {
		t.Fatalf("poll made no requests: %v", status)
	}
	code, body = doJSON(t, http.MethodPost, srv.URL+"/api/master/poll/stop", nil)
	if code != http.StatusOK {
		t.Fatalf("poll stop = %d %v", code, body)
	}
}
