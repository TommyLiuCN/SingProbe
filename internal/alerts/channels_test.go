package alerts_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/alerts"
)

const (
	hookURL  = "https://notify.example.com/v1/test?key=test-only-webhook-value"
	fakeBot  = "123456:unit_test_only_not_a_real_telegram_token"
	fakeChat = "-100123456"
)

func ptr(s string) *string { return &s }
func both() alerts.ChannelInput {
	return alerts.ChannelInput{WebhookURL: ptr(hookURL), TelegramToken: ptr(fakeBot), TelegramChatID: ptr(fakeChat)}
}
func hook() alerts.ChannelInput { return alerts.ChannelInput{WebhookURL: ptr(hookURL)} }

func TestChannelSecurity(t *testing.T) {
	ctx := t.Context()
	f := setup(t, false)
	if _, err := alerts.New(f.db, []byte("short"), false); err == nil {
		t.Fatal("accepted short key")
	}
	for _, url := range []string{
		"http://notify.example.com/hook", "https://localhost/hook", "https://127.0.0.1/hook",
		"https://[::1]/hook", "https://10.2.0.9/hook", "https://169.254.169.254/",
		"https://notify.example.com:4444/hook", "https://secret@notify.example.com",
		hookURL + "#fragment", "https://notify.example.com/" + strings.Repeat("x", 2048),
	} {
		err := f.SetChannels(ctx, alerts.ChannelInput{WebhookURL: ptr(url)})
		if !errors.Is(err, alerts.ErrInvalid) || strings.Contains(err.Error(), url) {
			t.Fatal("unsafe webhook accepted or exposed")
		}
	}
	invalid := []alerts.ChannelInput{
		{TelegramToken: ptr(fakeBot)},
		{TelegramChatID: ptr(fakeChat)},
		{TelegramToken: ptr(fakeBot + "/spoof"), TelegramChatID: ptr(fakeChat)},
		{TelegramToken: ptr(fakeBot), TelegramChatID: ptr("foo?arg=bar")},
	}
	for _, in := range invalid {
		in.WebhookURL = ptr(hookURL)
		if err := f.SetChannels(ctx, in); !errors.Is(err, alerts.ErrInvalid) || strings.Contains(err.Error(), fakeBot) {
			t.Fatal("bad Telegram channel accepted or exposed")
		}
	}
	got, err := f.Channels(ctx)
	check(t, err)
	if got.Webhook || got.Telegram {
		t.Fatal("channel replacement not atomic")
	}
	check(t, f.SetChannels(ctx, both()))
	got, err = f.Channels(ctx)
	check(t, err)
	b, err := json.Marshal(got)
	check(t, err)
	if string(b) != `{"webhook":true,"telegram":true}` {
		t.Fatal("response exposed credentials")
	}
	for _, name := range []string{"telegram", "webhook"} {
		var sealed []byte
		check(t, f.db.QueryRow("SELECT secret FROM alert_channels WHERE channel=?", name).Scan(&sealed))
		for _, value := range []string{fakeBot, fakeChat, hookURL, "test-only-webhook-value"} {
			if bytes.Contains(sealed, []byte(value)) {
				t.Fatal("database contains plaintext secret")
			}
		}
	}
	_, err = alerts.New(f.db, testKey, false)
	check(t, err)
	if _, err := alerts.New(f.db, bytes.Repeat([]byte{0xC7}, 32), false); err == nil || strings.Contains(err.Error(), fakeBot) {
		t.Fatal("wrong key accepted or leaked")
	}
	// Partial updates preserve omitted fields.
	check(t, f.SetChannels(ctx, alerts.ChannelInput{TelegramChatID: ptr("@valid_channel")}))
	check(t, f.SetChannels(ctx, alerts.ChannelInput{WebhookURL: ptr("")}))
	got, err = f.Channels(ctx)
	check(t, err)
	if got.Webhook || !got.Telegram {
		t.Fatal("unrelated channel changed")
	}
	check(t, f.SetChannels(ctx, alerts.ChannelInput{TelegramToken: ptr(""), TelegramChatID: ptr("")}))
	got, err = f.Channels(ctx)
	check(t, err)
	if got.Webhook || got.Telegram {
		t.Fatal("channel disable failed")
	}

	check(t, f.SetChannels(ctx, both()))
	f.exec("UPDATE alert_channels SET secret=(SELECT secret FROM alert_channels WHERE channel='webhook') WHERE channel='telegram'")
	if _, err := alerts.New(f.db, testKey, false); err == nil {
		t.Fatal("accepted credentials moved between channels")
	}
}

func TestDemoCannotNotify(t *testing.T) {
	f := setup(t, true)
	e, err := alerts.New(f.db, nil, true)
	check(t, err)
	if !errors.Is(e.SetChannels(t.Context(), both()), alerts.ErrInvalid) {
		t.Fatal("demo accepted credentials")
	}
	f.node("演示", "", start-60)
	f.tick(start)
	f.active("offline")
	f.pending(0)
	check(t, e.Deliver(t.Context(), start))
	got, err := e.Channels(t.Context())
	check(t, err)
	if got.Webhook || got.Telegram {
		t.Fatal("demo channels visible")
	}
}

func TestChannelReplacementDropsPending(t *testing.T) {
	f := setup(t, false)
	check(t, f.SetChannels(t.Context(), both()))
	n := f.node("测试", "", start-120)
	f.tick(start)
	f.pending(2)
	check(t, f.SetChannels(t.Context(), both()))
	f.pending(2) // Idempotent save does not drop pending alerts.
	check(t, f.SetChannels(t.Context(), alerts.ChannelInput{WebhookURL: ptr("https://new.example.com/receive")}))
	f.pending(1)
	f.exec("UPDATE nodes SET last_seen=? WHERE id=?", start+1, n)
	f.tick(start + 1)
	f.pending(2) // Telegram: alert and recovery. New webhook: neither.
	f.SetTestTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.telegram.org" {
			t.Fatal("orphan notification to a new destination")
		}
		return reply(200, `{"ok":true}`), nil
	}))
	check(t, f.Deliver(t.Context(), start+1))
	check(t, f.Deliver(t.Context(), start+2))
	f.pending(0)
}

func TestDeliveryAndReplacementSerialized(t *testing.T) {
	f := setup(t, false)
	ctx := t.Context()
	check(t, f.SetChannels(ctx, hook()))
	f.node("测试", "", start-60)
	f.tick(start)
	started, release := make(chan struct{}), make(chan struct{})
	f.SetTestTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-release
		return reply(204, ""), nil
	}))
	delivered, replaced := make(chan error, 1), make(chan error, 1)
	go func() { delivered <- f.Deliver(ctx, start) }()
	<-started
	// A concurrent tick cannot take a second copy of the in-flight job.
	check(t, f.Deliver(ctx, start))
	attempt := make(chan struct{})
	go func() {
		close(attempt)
		replaced <- f.SetChannels(ctx, alerts.ChannelInput{WebhookURL: ptr("")})
	}()
	<-attempt
	select {
	case <-replaced:
		close(release)
		t.Fatal("configuration returned before the old request completed")
	case <-time.After(25 * time.Millisecond):
		close(release)
	}
	check(t, <-delivered)
	check(t, <-replaced)
	f.pending(0)
}
