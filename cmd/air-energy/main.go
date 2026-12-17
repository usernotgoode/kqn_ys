package main

import (
	"context"
	"embed"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"ihmeng.cn/linux-client/internal/air"
	"ihmeng.cn/linux-client/internal/core"
)

//go:embed all:dist
var embeddedWeb embed.FS

var (
	AppVersion            = "0.2.0"
	DefaultNodeTarget     = ""
	DefaultOTAManifestURL = ""
)

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	addr := flag.String("addr", envOrDefault("IHMENG_LISTEN_ADDR", "127.0.0.1:8082"), "HTTP listen address")
	dataDir := flag.String("data-dir", envOrDefault("IHMENG_DATA_DIR", "./data/air-energy"), "Persistent data directory")
	installRoot := flag.String("install-root", envOrDefault("IHMENG_INSTALL_ROOT", "/opt/ihmeng/air-energy"), "OTA installation root")
	serviceName := flag.String("service-name", envOrDefault("IHMENG_SERVICE_NAME", "ihmeng-air-energy.service"), "systemd service name")
	manifestURL := flag.String("ota-manifest", envOrDefault("IHMENG_OTA_MANIFEST_URL", DefaultOTAManifestURL), "Optional OTA manifest URL")
	defaultPort := flag.String("default-port", envOrDefault("IHMENG_DEFAULT_PORT", ""), "Default RS-485 serial port path")
	isolated := flag.Bool("isolated", os.Getenv("IHMENG_ISOLATED") == "1", "Isolate physical serial ports for local dev")
	flag.Parse()

	dbPath := filepath.Join(*dataDir, "air-energy.sqlite3")
	db, err := core.OpenSQLite(dbPath)
	if err != nil {
		log.Fatalf("打开 SQLite 数据库失败: %v", err)
	}
	defer db.Close()

	if err := air.InitAirDatabase(db, *defaultPort); err != nil {
		log.Fatalf("初始化空气能数据库表失败: %v", err)
	}

	diag, err := core.NewDiagnosticStore(db)
	if err != nil {
		log.Fatalf("初始化诊断日志表失败: %v", err)
	}

	defaultPIN := envOrDefault("SCREEN_LOCK_PASSWORD", "123456")
	secretKey := envOrDefault("SCREEN_SECRET_KEY", "ihmeng-air-energy-secret")
	auth, err := core.NewAuthManager(db, defaultPIN, secretKey, "air_cabinet")
	if err != nil {
		log.Fatalf("初始化锁屏认证模块失败: %v", err)
	}

	ota := core.NewOTAManager(AppVersion, "air-energy", *installRoot, *serviceName, *manifestURL, diag)
	ota.SetNodeTarget(DefaultNodeTarget)
	ota.SetHealthURL("http://" + *addr + "/api/health")
	rt, err := air.NewAirRuntime(db, *dataDir, AppVersion, *installRoot, *isolated, diag, ota)
	if err != nil {
		log.Fatalf("启动空气能控制运行时失败: %v", err)
	}
	defer rt.Close()

	distSub, err := fs.Sub(embeddedWeb, "dist")
	if err != nil {
		log.Fatalf("读取内嵌前端资源失败: %v", err)
	}
	spa := core.NewSPAHandler(distSub)
	apiServer := air.NewAirHTTPServer(db, *dataDir, AppVersion, auth, diag, ota, rt)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           apiServer.Handler(spa),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("[空气能控制系统 v%s] 单文件服务已启动: http://%s (数据目录: %s, 硬件隔离: %v)", AppVersion, *addr, *dataDir, *isolated)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务监听失败: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Printf("[空气能控制系统] 正在安全退出...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
