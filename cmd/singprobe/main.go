// Command singprobe runs the single-instance SingProbe control plane.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/singprobe/singprobe"
	"github.com/singprobe/singprobe/internal/alerts"
	"github.com/singprobe/singprobe/internal/analysis"
	"github.com/singprobe/singprobe/internal/api"
	"github.com/singprobe/singprobe/internal/demo"
	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/store"
)

func main() {
	c := parseFlags()
	if c.version {
		fmt.Println("singprobe", model.Version)
		return
	}
	if c.check {
		if err := healthCheck(c.addr); err != nil {
			slog.Error("服务不可用", "error", err)
			os.Exit(1)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	if err := run(ctx, c); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("控制端退出", "error", err)
		os.Exit(1)
	}
}

func healthCheck(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	if host == "::" {
		host = "::1"
	}
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return nil
}

func run(ctx context.Context, c config) error {
	var secret string
	var err error
	if !c.demo {
		if secret, err = password(); err != nil {
			return err
		}
	}
	ln, err := net.Listen("tcp", c.addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	db, err := store.Open(c.dbPath, c.demo)
	if err != nil {
		return err
	}
	defer db.Close()
	var key []byte
	if c.demo {
		slog.Info("演示模式，全部数据均为模拟，禁用真实探针及外发通知")
		if err = demo.Seed(ctx, db, time.Now().Unix()); err != nil {
			return err
		}
	} else {
		var empty bool
		if err = db.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM alert_channels)").Scan(&empty); err != nil {
			return err
		}
		if key, err = loadKey(c.keyPath, empty); err != nil {
			return err
		}
	}
	engine, err := alerts.New(db, key, c.demo)
	if err != nil {
		return err
	}
	ui := singprobe.Assets()
	if ui == nil {
		slog.Warn("仅运行 API，请启动 Vite 开发服务器或执行 make build")
	}
	handler, err := api.New(api.Config{DB: db, Alerts: engine, Password: secret, Origin: c.origin, Demo: c.demo, Web: ui})
	if err != nil {
		return err
	}
	if err = engine.Evaluate(ctx, time.Now().Unix()); err != nil {
		return err
	}
	server := http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 75 * time.Second, MaxHeaderBytes: 16384}
	background, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	start := func(label string, interval time.Duration, immediate bool, job func(context.Context, int64) error) {
		wg.Go(func() { periodic(background, label, interval, immediate, job) })
	}
	start("历史维护", time.Hour, true, func(ctx context.Context, now int64) error { return maintain(ctx, db, now) })
	start("状态与告警", model.HeartbeatSec*time.Second, false, func(ctx context.Context, now int64) error {
		if c.demo {
			if err := demo.Tick(ctx, db, now); err != nil {
				return err
			}
		}
		err := engine.Evaluate(ctx, now)
		// The periodic refresh also covers silent agents going offline.
		handler.Refresh()
		return err
	})
	if !c.demo {
		start("通知投递", 5*time.Second, true, engine.Deliver)
	}
	result := make(chan error, 1)
	go func() { result <- server.Serve(ln) }()
	slog.Info("SingProbe 已启动", "version", model.Version, "listen", ln.Addr().String(), "demo", c.demo)
	select {
	case <-ctx.Done():
	case err = <-result:
	}
	stop()
	handler.Close()
	shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if e := server.Shutdown(shutdown); e != nil {
		_ = server.Close()
		if err == nil {
			err = e
		}
	}
	wg.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Jobs never overlap with their previous run. Failures retry on the next tick.
func periodic(ctx context.Context, label string, interval time.Duration, immediate bool, job func(context.Context, int64) error) {
	timer := time.NewTicker(interval)
	defer timer.Stop()
	run := func() {
		if err := job(ctx, time.Now().Unix()); err != nil && ctx.Err() == nil {
			slog.Error(label, "error", err)
		}
	}
	if immediate {
		run()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			run()
		}
	}
}

func maintain(ctx context.Context, db *sql.DB, now int64) error {
	settings, err := store.Settings(ctx, db)
	if err != nil {
		return err
	}
	if err = analysis.Maintain(ctx, db, now, settings); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "DELETE FROM events WHERE resolved_at>0 AND resolved_at<?", now-86400*int64(settings.AggregateDays))
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "PRAGMA optimize")
	return err
}
