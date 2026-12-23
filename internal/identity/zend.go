package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ZendSender delivers codes through Zend's messages API
// (https://tryzend.com/docs). We make and check the codes ourselves; Zend
// only carries the message. Zend's own OTP API is deliberately not used.
type ZendSender struct {
	APIKey   string
	BaseURL  string // defaults to https://api.tryzend.com
	SenderID string // approved SMS sender ID; empty uses the account default
	// WhatsApp needs a template approved by WhatsApp, with one variable for the code.
	WhatsAppTemplateID string
	WhatsAppCodeParam  string // the template's variable name; defaults to "code"
	HTTP               *http.Client
}

const zendDefaultURL = "https://api.tryzend.com"

// smsText is the SMS body. Under 160 characters so it's a single part.
func smsText(code string) string {
	return fmt.Sprintf("Your 1 Million Club code is %s. It expires in 5 minutes. Don't share it with anyone.", code)
}

type zendMessage struct {
	To                string            `json:"to"`
	PreferredChannels []string          `json:"preferred_channels"`
	Body              string            `json:"body,omitempty"`
	SenderID          string            `json:"sender_id,omitempty"`
	TemplateID        string            `json:"template_id,omitempty"`
	TemplateParams    map[string]string `json:"template_params,omitempty"`
}

// Send posts one message. It never retries: Zend has no idempotency key, so
// a retry after a timeout could send a second code. The member can tap resend.
func (z ZendSender) Send(ctx context.Context, m Message) (string, error) {
	msg := zendMessage{To: m.Phone, PreferredChannels: []string{string(m.Channel)}}
	switch m.Channel {
	case ChannelSMS:
		msg.Body = smsText(m.Code)
		msg.SenderID = z.SenderID
	case ChannelWhatsApp:
		if z.WhatsAppTemplateID == "" {
			return "", errors.New("zend: no WhatsApp template configured (ZEND_WHATSAPP_TEMPLATE_ID)")
		}
		param := z.WhatsAppCodeParam
		if param == "" {
			param = "code"
		}
		msg.TemplateID = z.WhatsAppTemplateID
		msg.TemplateParams = map[string]string{param: m.Code}
	default:
		return "", fmt.Errorf("zend: unknown channel %q", m.Channel)
	}

	body, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}
	base := z.BaseURL
	if base == "" {
		base = zendDefaultURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/messages", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", z.APIKey)

	client := z.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("zend: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", fmt.Errorf("zend: reading response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// Only the status and Zend's error class are kept. Their message text
		// can echo the number, and errors end up in our logs.
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return "", fmt.Errorf("zend: HTTP %d %s", resp.StatusCode, e.Error)
	}
	var ok struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &ok); err != nil || ok.ID == "" {
		return "", fmt.Errorf("zend: HTTP %d with no message id", resp.StatusCode)
	}
	return ok.ID, nil
}
