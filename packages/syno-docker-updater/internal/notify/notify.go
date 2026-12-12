package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"syno-docker-updater/internal/config"
)

type Event struct {
	Type    string // updated | failed | rolled_back | available | test
	Title   string
	Body    string
	Entry   *config.HistoryEntry
	Created time.Time
}

func Dispatch(ctx context.Context, channels []config.NotifyChannel, ev Event) []string {
	var errs []string
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		if ev.Type != "test" && !channelWantsEvent(ch, ev.Type) {
			continue
		}
		if err := SendOne(ctx, ch, ev); err != nil {
			errs = append(errs, fmt.Sprintf("[%s] %v", ch.Name, err))
		}
	}
	return errs
}

func channelWantsEvent(ch config.NotifyChannel, evType string) bool {
	if len(ch.Events) == 0 {
		return evType == "updated" || evType == "failed" || evType == "rolled_back"
	}
	for _, e := range ch.Events {
		if e == evType || e == "*" {
			return true
		}
	}
	return false
}

func SendOne(ctx context.Context, ch config.NotifyChannel, ev Event) error {
	hc := &http.Client{Timeout: 15 * time.Second}
	switch strings.ToLower(strings.TrimSpace(ch.Type)) {
	case "webhook":
		return sendWebhook(ctx, hc, ch, ev)
	case "bark":
		return sendBark(ctx, hc, ch, ev)
	case "telegram":
		return sendTelegram(ctx, hc, ch, ev)
	case "wecom":
		return sendWeCom(ctx, hc, ch, ev)
	case "dingtalk":
		return sendDingTalk(ctx, hc, ch, ev)
	default:
		return fmt.Errorf("不支持的通知类型: %s", ch.Type)
	}
}

func postJSON(ctx context.Context, hc *http.Client, targetURL string, payload any, headers map[string]string) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func sendWebhook(ctx context.Context, hc *http.Client, ch config.NotifyChannel, ev Event) error {
	if ch.URL == "" {
		return fmt.Errorf("Webhook URL 为空")
	}
	payload := map[string]any{
		"source":    "SynoDockerUpdater",
		"event":     ev.Type,
		"title":     ev.Title,
		"message":   ev.Body,
		"timestamp": ev.Created.Format(time.RFC3339),
		"entry":     ev.Entry,
	}
	headers := map[string]string{}
	if ch.Token != "" {
		headers["Authorization"] = "Bearer " + ch.Token
	}
	return postJSON(ctx, hc, ch.URL, payload, headers)
}

func sendBark(ctx context.Context, hc *http.Client, ch config.NotifyChannel, ev Event) error {
	if ch.URL == "" {
		return fmt.Errorf("Bark URL 为空")
	}
	target := strings.TrimRight(ch.URL, "/")
	payload := map[string]any{
		"title": ev.Title,
		"body":  ev.Body,
		"group": "SynoDockerUpdater",
	}
	return postJSON(ctx, hc, target, payload, nil)
}

func sendTelegram(ctx context.Context, hc *http.Client, ch config.NotifyChannel, ev Event) error {
	if ch.Token == "" || ch.ChatID == "" {
		return fmt.Errorf("Telegram 需填写 Bot Token 和 Chat ID")
	}
	base := strings.TrimRight(ch.URL, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	target := fmt.Sprintf("%s/bot%s/sendMessage", base, ch.Token)
	payload := map[string]any{
		"chat_id": ch.ChatID,
		"text":    fmt.Sprintf("%s\n\n%s", ev.Title, ev.Body),
	}
	return postJSON(ctx, hc, target, payload, nil)
}

func sendWeCom(ctx context.Context, hc *http.Client, ch config.NotifyChannel, ev Event) error {
	if ch.URL == "" {
		return fmt.Errorf("企业微信 Webhook URL 为空")
	}
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": fmt.Sprintf("### %s\n%s", ev.Title, ev.Body),
		},
	}
	return postJSON(ctx, hc, ch.URL, payload, nil)
}

func sendDingTalk(ctx context.Context, hc *http.Client, ch config.NotifyChannel, ev Event) error {
	if ch.URL == "" {
		return fmt.Errorf("钉钉 Webhook URL 为空")
	}
	target := ch.URL
	if ch.Secret != "" {
		ts := time.Now().UnixMilli()
		strToSign := fmt.Sprintf("%d\n%s", ts, ch.Secret)
		mac := hmac.New(sha256.New, []byte(ch.Secret))
		mac.Write([]byte(strToSign))
		sign := url.QueryEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target = fmt.Sprintf("%s%stimestamp=%d&sign=%s", target, sep, ts, sign)
	}
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": ev.Title,
			"text":  fmt.Sprintf("### %s\n\n%s", ev.Title, ev.Body),
		},
	}
	return postJSON(ctx, hc, target, payload, nil)
}
