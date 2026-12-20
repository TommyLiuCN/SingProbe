package alerts

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/policy"
)

const (
	maxPending = 1024 // Per channel, including recoveries.
	maxAgeSec  = 24 * 60 * 60
)

var (
	retryDelays = [...]int64{15, 60, 300}
	ErrDelivery = errors.New("notification delivery failed")
)

func notificationClient() *http.Client {
	return &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            policy.DialContext,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:    3 * time.Second,
			ResponseHeaderTimeout:  3 * time.Second,
			MaxResponseHeaderBytes: 16 << 10,
			DisableCompression:     true,
			DisableKeepAlives:      true,
		},
	}
}

// Deliver processes at most one pending message per destination per tick.
// A single sender and per-channel FIFO keep recoveries behind their alerts.
// Deliberately use at-least-once delivery: a crash after a successful HTTP
// request but before its SQLite acknowledgment may result in a retry.
func (e *Engine) Deliver(ctx context.Context, now int64) error {
	if e.demo || !e.sending.TryLock() {
		return nil
	}
	defer e.sending.Unlock()
	var ret error
	for _, channel := range allChannels {
		if err := e.deliverOne(ctx, channel, now); err != nil {
			ret = errors.Join(ret, fmt.Errorf("%s: %w", channel, err))
		}
	}
	return ret
}

type notice struct {
	DeliveryID string      `json:"delivery_id"`
	Status     string      `json:"status"`
	Event      model.Event `json:"event"`
}

func (e *Engine) deliverOne(ctx context.Context, channel string, now int64) error {
	var n notice
	var id, due int64
	var attempts int
	var secret []byte
	ev := &n.Event
	err := e.db.QueryRowContext(ctx, `SELECT o.id,o.attempts,o.due_at,c.secret,o.phase,
            e.id,e.node_id,e.target_id,e.kind,e.message,e.started_at,e.resolved_at
        FROM alert_outbox AS o
        JOIN alert_channels AS c ON c.channel=o.channel
        JOIN events AS e ON e.id=o.event_id
        WHERE o.channel=? ORDER BY o.id LIMIT 1`, channel).Scan(
		&id, &attempts, &due, &secret, &n.Status, &ev.ID, &ev.NodeID, &ev.TargetID, &ev.Kind,
		&ev.Message, &ev.StartedAt, &ev.ResolvedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if due > now {
		return nil
	}
	if attempts < 0 || due < now-maxAgeSec {
		return e.abandon(ctx, ev.ID, channel)
	}
	if n.Status == "firing" {
		ev.ResolvedAt = 0
	}
	n.DeliveryID = fmt.Sprintf("event-%d-%s", ev.ID, n.Status)
	c, err := e.open(channel, secret)
	if err != nil {
		return err
	}
	if e.send(ctx, channel, c, n) {
		_, err = e.db.ExecContext(ctx, "DELETE FROM alert_outbox WHERE id=?", id)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if attempts >= len(retryDelays) {
		return e.abandon(ctx, ev.ID, channel)
	}
	_, err = e.db.ExecContext(ctx, "UPDATE alert_outbox SET attempts=attempts+1,due_at=? WHERE id=?", now+retryDelays[attempts], id)
	return errors.Join(ErrDelivery, err)
}

func (e *Engine) abandon(ctx context.Context, eventID int64, channel string) error {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := discard(ctx, tx, eventID, channel); err != nil {
		return err
	}
	return errors.Join(ErrDelivery, tx.Commit())
}

// Drop both phases together so a failed opening never yields an orphan recovery.
func discard(ctx context.Context, tx *sql.Tx, eventID int64, channel string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM alert_outbox WHERE event_id=? AND channel=?", eventID, channel); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE events SET notified_channels=notified_channels & ? WHERE id=?", ^channelBit(channel), eventID)
	return err
}

func (n notice) telegramText() string {
	started := time.Unix(n.Event.StartedAt, 0).In(beijing).Format(time.DateTime)
	if n.Status == "resolved" {
		resolved := time.Unix(n.Event.ResolvedAt, 0).In(beijing).Format(time.DateTime)
		return fmt.Sprintf("【SingProbe 恢复】#%d\n原告警 %s\n触发于 %s\n恢复于 %s（北京时间）", n.Event.ID, n.Event.Message, started, resolved)
	}
	return fmt.Sprintf("【SingProbe 告警】#%d\n%s\n北京时间 %s", n.Event.ID, n.Event.Message, started)
}

// Never return raw request errors, response bodies or Location headers: all
// three may contain tokens or full webhook URLs.
func (e *Engine) send(ctx context.Context, channel string, c credentials, n notice) bool {
	endpoint := c.URL
	var payload any = n
	if channel == telegram {
		endpoint = "https://api.telegram.org/bot" + c.Token + "/sendMessage"
		payload = map[string]any{"chat_id": c.ChatID, "text": n.telegramText(), "link_preview_options": map[string]bool{"is_disabled": true}}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SingProbe/"+model.Version)
	req.Header.Set("X-SingProbe-Delivery", n.DeliveryID)
	resp, err := e.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return false
	}
	if channel == telegram {
		var result struct {
			OK bool `json:"ok"`
		}
		return json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&result) == nil && result.OK
	}
	return true
}
