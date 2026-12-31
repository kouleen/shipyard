// Package service 承载应用配置管理、流水线调度与运行状态记录。
package service

import (
	"context"
	"errors"
	"sync"

	"github.com/kouleen/shipyard/internal/config"
	"github.com/kouleen/shipyard/internal/event"
	"github.com/kouleen/shipyard/internal/model"
	"github.com/kouleen/shipyard/internal/runner"
	"github.com/kouleen/shipyard/internal/store"
)

// 流水线调度相关错误。
var (
	// ErrQueueFull 等待队列已满，调用方应返回 429。
	ErrQueueFull = errors.New("构建队列已满，请稍后重试")
	// ErrProjectDisabled 应用已停用。
	ErrProjectDisabled = errors.New("应用已停用，无法触发构建")
)

// Service 业务服务：项目 CRUD、流水线队列、运行记录与实时事件。
type Service struct {
	cfg    *config.Config
	store  *store.Store
	broker *event.Broker
	exec   runner.Executor

	queue chan job
	locks sync.Map
	wg    sync.WaitGroup

	sessions *sessionStore
}

// job 队列中待执行的运行 ID。
type job struct {
	runID uint
}

// New 创建业务服务。
func New(cfg *config.Config, st *store.Store, broker *event.Broker, exec runner.Executor) *Service {
	return &Service{
		cfg:      cfg,
		store:    st,
		broker:   broker,
		exec:     exec,
		queue:    make(chan job, cfg.QueueSize),
		sessions: newSessionStore(),
	}
}

// DB 暴露存储句柄供健康检查等只读场景使用。
func (s *Service) DB() *store.Store { return s.store }

// Broker 暴露事件总线。
func (s *Service) Broker() *event.Broker { return s.broker }

// Start 启动 MaxParallel 个流水线 worker，随 ctx 退出。
func (s *Service) Start(ctx context.Context) {
	for i := 0; i < s.cfg.MaxParallel; i++ {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.worker(ctx)
		}()
	}
}

// Wait 等待全部 worker 退出，保证存储关闭前后台协程已停止写库。
func (s *Service) Wait() { s.wg.Wait() }

// projectLock 返回项目级互斥锁：同一应用的多次触发串行执行，避免并发重建容器。
func (s *Service) projectLock(projectID uint) *sync.Mutex {
	value, _ := s.locks.LoadOrStore(projectID, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// publishRun 广播不含日志的运行视图，驱动应用卡片与构建列表实时刷新。
func (s *Service) publishRun(run *model.Run) {
	run.FillView()
	view := *run
	view.Logs = ""
	s.broker.Publish(event.Event{Type: event.TypeRunUpdate, Data: view})
}
