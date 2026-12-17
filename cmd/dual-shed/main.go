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

	"ihmeng.cn/linux-client/internal/core"
	"ihmeng.cn/linux-client/internal/dual"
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
	addr := flag.String("addr", envOrDefault("IHMENG_LISTEN_ADDR", "127.0.0.1:8080"), "HTTP listen address")
	dataDir := flag.String("data-dir", envOrDefault("IHMENG_DATA_DIR", "./data/dual-shed"), "Persistent data directory")
	installRoot := flag.String("install-root", envOrDefault("IHMENG_INSTALL_ROOT", "/opt/ihmeng/dual-shed"), "OTA installation root")
	serviceName := flag.String("service-name", envOrDefault("IHMENG_SERVICE_NAME", "ihmeng-dual-shed.service"), "systemd service name")
	manifestURL := flag.String("ota-manifest", envOrDefault("IHMENG_OTA_MANIFEST_URL", DefaultOTAManifestURL), "Optional OTA manifest URL")
	siteName := flag.String("site-name", envOrDefault("SITE_NAME", "智慧梁场"), "Site display name")
	defaultPort := flag.String("default-port", envOrDefault("IHMENG_DEFAULT_PORT", ""), "Default RS-485 serial port path")
	isolated := flag.Bool("isolated", os.Getenv("IHMENG_ISOLATED") == "1", "Isolate physical serial ports for local dev")
	flag.Parse()

	dbPath := filepath.Join(*dataDir, "dual-shed.sqlite3")
	db, err := core.OpenSQLite(dbPath)
	if err != nil {
		log.Fatalf("打开 SQLite 数据库失败: %v", err)
	}
	defer db.Close()

	if err := dual.InitDualDatabase(db, *defaultPort); err != nil {
		log.Fatalf("初始化双棚数据库表失败: %v", err)
	}

	diag, err := core.NewDiagnosticStore(db)
	if err != nil {
		log.Fatalf("初始化诊断日志表失败: %v", err)
	}

	defaultPIN := envOrDefault("SCREEN_LOCK_PASSWORD", "123456")
	secretKey := envOrDefault("SCREEN_SECRET_KEY", "ihmeng-dual-shed-secret")
	auth, err := core.NewAuthManager(db, defaultPIN, secretKey, "curing_screen")
	if err != nil {
		log.Fatalf("初始化锁屏认证模块失败: %v", err)
	}

	ota := core.NewOTAManager(AppVersion, "dual-shed", *installRoot, *serviceName, *manifestURL, diag)
	ota.SetNodeTarget(DefaultNodeTarget)
	ota.SetHealthURL("http://" + *addr + "/api/health")
	rt, err := dual.NewDualRuntime(db, *dataDir, AppVersion, *siteName, *isolated, diag, ota)
	if err != nil {
		log.Fatalf("启动双棚控制运行时失败: %v", err)
	}
	defer rt.Close()

	distSub, err := fs.Sub(embeddedWeb, "dist")
	if err != nil {
		log.Fatalf("读取内嵌前端资源失败: %v", err)
	}
	spa := core.NewSPAHandler(distSub)
	apiServer := dual.NewDualHTTPServer(db, *dataDir, AppVersion, *siteName, auth, diag, ota, rt)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           apiServer.Handler(spa),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("[双棚养生系统 v%s] 单文件服务已启动: http://%s (数据目录: %s, 硬件隔离: %v)", AppVersion, *addr, *dataDir, *isolated)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务监听失败: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Printf("[双棚养生系统] 正在安全退出...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
