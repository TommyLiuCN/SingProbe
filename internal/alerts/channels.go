package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/singprobe/singprobe/internal/policy"
)

// Channels exposes presence only. Neither full URLs nor partial tokens are returned.
type Channels struct {
	Webhook  bool `json:"webhook"`
	Telegram bool `json:"telegram"`
}

// ChannelInput is write-only. Omitted values are preserved. Empty strings
// remove a channel (clear both Telegram fields together).
type ChannelInput struct {
	WebhookURL     *string `json:"webhook_url"`
	TelegramToken  *string `json:"telegram_token"`
	TelegramChatID *string `json:"telegram_chat_id"`
}

const (
	webhook  = "webhook"
	telegram = "telegram"

	webhookBit  = 1
	telegramBit = 2
)

var (
	allChannels    = []string{webhook, telegram}
	botToken       = regexp.MustCompile(`^[1-9][0-9]{4,19}:[A-Za-z0-9_-]{20,128}$`)
	chatID         = regexp.MustCompile(`^(-?[1-9][0-9]{0,18}|@[A-Za-z][A-Za-z0-9_]{4,31})$`)
	errCredentials = errors.New("cannot open alert credentials, check the configured key")
)

func channelBit(name string) int {
	switch name {
	case webhook:
		return webhookBit
	case telegram:
		return telegramBit
	}
	return 0
}

func available(ctx context.Context, q querier) (int, error) {
	rows, err := q.QueryContext(ctx, "SELECT channel FROM alert_channels")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var mask int
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return 0, err
		}
		mask |= channelBit(name)
	}
	return mask, rows.Err()
}

func (e *Engine) Channels(ctx context.Context) (Channels, error) {
	if e.demo {
		return Channels{}, nil
	}
	mask, err := available(ctx, e.db)
	return Channels{Webhook: mask&webhookBit != 0, Telegram: mask&telegramBit != 0}, err
}

type credentials struct {
	URL    string `json:"url,omitempty"`
	Token  string `json:"token,omitempty"`
	ChatID string `json:"chat_id,omitempty"`
}

func (c credentials) validate(name string) error {
	switch name {
	case webhook:
		if len(c.URL) > 2048 || policy.ValidateWebhook(c.URL) != nil {
			return fmt.Errorf("%w，Webhook 需要有效的公网 HTTPS 地址", ErrInvalid)
		}
	case telegram:
		if !botToken.MatchString(c.Token) || !chatID.MatchString(c.ChatID) {
			return fmt.Errorf("%w，请检查 Telegram 令牌和会话 ID", ErrInvalid)
		}
	default:
		return ErrInvalid
	}
	return nil
}

// The associated data prevents transplanting credentials between channels.
func aad(channel string) []byte { return []byte("singprobe:v1:alerts:" + channel) }

func (e *Engine) open(channel string, sealed []byte) (credentials, error) {
	raw, err := e.aead.Open(nil, nil, sealed, aad(channel))
	var c credentials
	if err != nil || json.Unmarshal(raw, &c) != nil || c.validate(channel) != nil {
		return credentials{}, errCredentials
	}
	return c, nil
}

func (e *Engine) SetChannels(ctx context.Context, in ChannelInput) error {
	if e.demo {
		return fmt.Errorf("%w，演示模式不允许配置通知", ErrInvalid)
	}
	// Commit the replacement only after in-flight requests have finished.
	// An old destination cannot receive new requests after this method returns.
	e.sending.Lock()
	defer e.sending.Unlock()
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, channel := range allChannels {
		if (channel == webhook && in.WebhookURL == nil) || (channel == telegram && in.TelegramToken == nil && in.TelegramChatID == nil) {
			continue
		}
		var old credentials
		var secret []byte
		err := tx.QueryRowContext(ctx, "SELECT secret FROM alert_channels WHERE channel=?", channel).Scan(&secret)
		if err == nil {
			old, err = e.open(channel, secret)
			if err != nil {
				return err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		next := old
		switch channel {
		case webhook:
			next.URL = *in.WebhookURL
		case telegram:
			if in.TelegramToken != nil {
				next.Token = *in.TelegramToken
			}
			if in.TelegramChatID != nil {
				next.ChatID = *in.TelegramChatID
			}
		}
		if next != old {
			if err := e.replace(ctx, tx, channel, next); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (e *Engine) replace(ctx context.Context, tx *sql.Tx, channel string, c credentials) error {
	// A new destination must not receive pending messages or orphaned
	// recoveries for alerts previously queued for the old destination.
	if _, err := tx.ExecContext(ctx, "DELETE FROM alert_channels WHERE channel=?", channel); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE events SET notified_channels = notified_channels & ?
        WHERE resolved_at=0 AND (notified_channels & ?)<>0`, ^channelBit(channel), channelBit(channel)); err != nil {
		return err
	}
	if c == (credentials{}) {
		return nil
	}
	if err := c.validate(channel); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	// NewGCMWithRandomNonce prepends the nonce to the sealed ciphertext.
	sealed := e.aead.Seal(nil, nil, raw, aad(channel))
	_, err = tx.ExecContext(ctx, "INSERT INTO alert_channels(channel,secret) VALUES(?,?)", channel, sealed)
	return err
}
