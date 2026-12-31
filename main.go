// Shipyard 入口：装配配置、存储、事件总线、Docker 执行器与 HTTP 服务，
// 启动流水线 worker，并在收到退出信号时优雅关闭。
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kouleen/shipyard/internal/api"
	"github.com/kouleen/shipyard/internal/config"
	"github.com/kouleen/shipyard/internal/event"
	"github.com/kouleen/shipyard/internal/runner"
	"github.com/kouleen/shipyard/internal/service"
	"github.com/kouleen/shipyard/internal/store"
)

func main() {
	cfg := config.Load()

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("初始化存储失败: %v", err)
	}
	defer st.Close()
	if err := os.MkdirAll(cfg.WorkDir, 0o755); err != nil {
		log.Fatalf("创建工作目录失败: %v", err)
	}

	broker := event.New()
	exec := runner.NewDockerExecutor(cfg.WorkDir, cfg.GitBin)
	svc := service.New(cfg, st, broker, exec)

	generated, err := svc.EnsureAdmin()
	if err != nil {
		log.Fatalf("初始化管理员账号失败: %v", err)
	}
	if generated != "" {
		adminUser := cfg.AdminUser
		if adminUser == "" {
			adminUser = "admin"
		}
		log.Printf("首次启动已生成管理员账号 %s，初始密码: %s（请妥善保存；设置 SHIPYARD_ADMIN_PASSWORD 可固定密码）", adminUser, generated)
	}

	// 上次进程遗留的 queued/running 运行统一标记中断，避免界面永远停在「进行中」。
	svc.RecoverInterrupted()

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	svc.Start(rootCtx)

	router, err := api.NewHandler(svc).NewRouter()
	if err != nil {
		log.Fatalf("初始化路由失败: %v", err)
	}
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		// SSE 长连接的请求 context 随 rootCtx 取消，Shutdown 无需等待连接超时。
		BaseContext: func(net.Listener) context.Context { return rootCtx },
	}

	go func() {
		log.Printf("Shipyard 启动，监听 %s（数据库: %s，工作目录: %s，并发: %d）",
			cfg.HTTPAddr, cfg.DBPath, cfg.WorkDir, cfg.MaxParallel)
		if serveErr := srv.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Fatalf("HTTP 服务异常: %v", serveErr)
		}
	}()

	<-rootCtx.Done()
	log.Println("收到退出信号，开始优雅关闭…")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP 关闭超时: %v", err)
	}
	// 等流水线 worker 退出后再由 defer 关闭数据库，避免关闭后仍写库。
	svc.Wait()
	log.Println("Shipyard 已退出")
}
