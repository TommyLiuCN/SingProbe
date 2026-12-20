package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/singprobe/singprobe/internal/model"
)

type controller struct {
	endpoint string
	client   *http.Client
}

func newController(origin string) (*controller, error) {
	endpoint, err := controllerURL(origin)
	if err != nil {
		return nil, err
	}
	return &controller{
		endpoint: endpoint,
		client: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				Proxy: nil, DisableCompression: true,
				TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
				MaxResponseHeaderBytes: 16 << 10, MaxIdleConns: 1, IdleConnTimeout: 45 * time.Second,
			},
		},
	}, nil
}

type statusError int

func (e statusError) Error() string {
	if e == 401 || e == 403 {
		return "探针认证被拒绝，请检查密钥或吊销状态"
	}
	return fmt.Sprintf("控制端返回 HTTP %d", e)
}

func (c *controller) exchange(ctx context.Context, token string, h model.Heartbeat) (model.Plan, error) {
	var plan model.Plan
	b, err := json.Marshal(h)
	if err != nil || len(b) > 256<<10 {
		return plan, errors.New("心跳数据无效或过大")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(b))
	if err != nil {
		return plan, errors.New("控制端请求无效")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "SingProbe-Agent/"+model.Version)
	resp, err := c.client.Do(req)
	if err != nil {
		// Avoid proxy, response or credential-bearing redirect text in logs.
		return plan, errors.New("无法连接控制端，请检查地址、证书与网络")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return plan, statusError(resp.StatusCode)
	}
	const maxPlan = 128 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPlan+1))
	if err != nil || len(data) > maxPlan || json.Unmarshal(data, &plan) != nil {
		return model.Plan{}, errors.New("控制端响应无效或过大")
	}
	now := time.Now().Unix()
	if plan.ServerTime < now-100 || plan.ServerTime > now+100 {
		return model.Plan{}, errors.New("控制端与探针时钟偏差过大，请检查时间同步")
	}
	return plan, nil
}

type session struct {
	cfg        Config
	controller *controller
	collector  *collector
	scheduler  *scheduler
	token      string
	pending    []model.Result
}

func (s *session) round(ctx context.Context) error {
	token, err := s.cfg.credential()
	if err != nil {
		s.scheduler.stop()
		return err
	}
	if token != s.token {
		// Never attach the previous node's queued observations to new credentials.
		s.scheduler.stop()
		s.pending = nil
		for len(s.scheduler.results) > 0 {
			<-s.scheduler.results
		}
		s.token = token
	}
	// On transport errors retain only a bounded, recent queue; the controller
	// deduplicates retransmissions by target and timestamp.
	for len(s.pending) < batchSize && len(s.scheduler.results) > 0 {
		s.pending = append(s.pending, <-s.scheduler.results)
	}
	cutoff := time.Now().Unix() + s.scheduler.offset.Load() - 110
	fresh := make([]model.Result, 0, len(s.pending))
	for _, r := range s.pending {
		if r.At >= cutoff {
			fresh = append(fresh, r)
		}
	}
	s.pending = fresh
	plan, err := s.controller.exchange(ctx, token, model.Heartbeat{System: s.collector.sample(), Results: s.pending})
	if err != nil {
		s.scheduler.stop()
		var status statusError
		if errors.As(err, &status) && status < 500 && status != 429 {
			s.pending = nil
		}
		return err
	}
	s.pending = nil
	return s.scheduler.update(ctx, plan)
}

// Run keeps a probe online until cancellation. Every successful heartbeat is a
// fresh authorization lease. A failure immediately cancels all target workers.
func Run(ctx context.Context, cfg Config, logger *log.Logger) error {
	c, err := newController(cfg.Server)
	if err != nil {
		return err
	}
	defer c.client.CloseIdleConnections()
	if _, err := cfg.credential(); err != nil {
		return err
	}
	allowed, err := parseAllow(cfg.Allow)
	if err != nil {
		return err
	}
	s := session{cfg: cfg, controller: c, collector: newCollector(), scheduler: newScheduler(newMeter(allowed, cfg.State))}
	defer s.scheduler.stop()
	logger.Printf("SingProbe %s 已启动，本地授权 %d 项", model.Version, len(allowed))
	// Prime /proc/stat for a first CPU delta without delaying later heartbeats.
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(100 * time.Millisecond):
	}
	ticker := time.NewTicker(model.HeartbeatSec * time.Second)
	defer ticker.Stop()
	connected := false
	for {
		err = s.round(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			logger.Printf("暂停测量，稍后重试。%v", err)
		} else if !connected {
			logger.Printf("控制端已连接，收到 %d 个启用任务", len(s.scheduler.jobs))
		}
		connected = err == nil
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
