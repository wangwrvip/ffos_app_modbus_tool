package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
)

// defaultPort 是本地直接运行且未设置 FFOS_APP_SOCKET/FFOS_APP_PORT 时的默认端口。
const defaultPort = "18090"

// newHandler 构建服务应用的 HTTP 处理器（使用默认配置目录与临时数据表，供简单调试与测试）。
// 参数 uiDir 为前端目录（相对应用工作目录）；返回 http.Handler。
func newHandler(uiDir string) http.Handler {
	app := NewApp(configDir())
	return app.Handler(uiDir)
}

// newAppHandler 构建带指定配置目录的应用处理器（供 main 使用）。
func newAppHandler(uiDir, cfgDir string) http.Handler {
	app := NewApp(cfgDir)
	return app.Handler(uiDir)
}

// main 根据 ffos 注入的环境变量监听 Unix socket 或 127.0.0.1 端口并启动 HTTP 服务。
func main() {
	app := NewApp(configDir())
	// 按配置自动启动主站轮询（若启用）
	if cfg := app.Config(); cfg.Mode == ModeMaster && cfg.Poll.Enabled {
		// 轮询由页面通过 API 控制；启动时仅提示，不强启，避免无目标设备时刷错误日志
		log.Printf("[modbus] master poll enabled in config; start it from the UI")
	}
	handler := app.Handler(filepath.Join(".", "ui"))
	var (
		ln  net.Listener
		err error
	)
	if socket := os.Getenv("FFOS_APP_SOCKET"); socket != "" {
		_ = os.MkdirAll(filepath.Dir(socket), 0o755)
		_ = os.Remove(socket)
		ln, err = net.Listen("unix", socket)
	} else {
		port := os.Getenv("FFOS_APP_PORT")
		if port == "" {
			port = defaultPort
		}
		ln, err = net.Listen("tcp", "127.0.0.1:"+port)
	}
	if err != nil {
		log.Fatalf("listen failed: %v", err)
	}
	log.Printf("ffos modbustool listening on %s", ln.Addr())
	if err := http.Serve(ln, handler); err != nil {
		log.Fatalf("serve failed: %v", err)
	}
}
