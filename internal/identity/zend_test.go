package identity

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// captured is what the fake Zend received.
type captured struct {
	body map[string]any
	key  string
}

func zendServer(t *testing.T, status int, reply string, c *captured) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/messages" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		c.key = r.Header.Get("x-api-key")
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &c.body); err != nil {
			t.Errorf("body is not JSON: %s", b)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestZendSender(t *testing.T) {
	const okReply = `{"id":"6884da240f0e633b7b979bff","status":"pending","message":"Message queued for processing"}`

	t.Run("SMS carries the code in the body, with the sender ID", func(t *testing.T) {
		var c captured
		srv := zendServer(t, http.StatusOK, okReply, &c)
		z := ZendSender{APIKey: "test-key", BaseURL: srv.URL, SenderID: "1MClub"}

		id, err := z.Send(t.Context(), Message{Phone: "+233240000001", Channel: ChannelSMS, Code: "482913"})
		if err != nil {
			t.Fatal(err)
		}
		if id != "6884da240f0e633b7b979bff" || c.key != "test-key" {
			t.Errorf("id %q, key %q", id, c.key)
		}
		if c.body["to"] != "+233240000001" || c.body["sender_id"] != "1MClub" ||
			!strings.Contains(c.body["body"].(string), "482913") {
			t.Errorf("body = %v", c.body)
		}
		if ch := c.body["preferred_channels"].([]any); len(ch) != 1 || ch[0] != "sms" {
			t.Errorf("channels = %v", ch)
		}
		if len(smsText("000000")) > 160 {
			t.Error("the SMS is longer than one part")
		}
	})

	t.Run("WhatsApp uses the template with the code as a variable", func(t *testing.T) {
		var c captured
		srv := zendServer(t, http.StatusOK, okReply, &c)
		z := ZendSender{APIKey: "k", BaseURL: srv.URL, WhatsAppTemplateID: "tmpl1"}

		if _, err := z.Send(t.Context(), Message{Phone: "+447700900001", Channel: ChannelWhatsApp, Code: "482913"}); err != nil {
			t.Fatal(err)
		}
		params, _ := c.body["template_params"].(map[string]any)
		if c.body["template_id"] != "tmpl1" || params["code"] != "482913" || c.body["body"] != nil {
			t.Errorf("body = %v", c.body)
		}
	})

	t.Run("WhatsApp without a template fails before calling Zend", func(t *testing.T) {
		z := ZendSender{APIKey: "k", BaseURL: "http://127.0.0.1:1"}
		if _, err := z.Send(t.Context(), Message{Phone: "+447700900001", Channel: ChannelWhatsApp, Code: "1"}); err == nil {
			t.Error("expected an error")
		}
	})

	t.Run("an error keeps the status but drops Zend's message text", func(t *testing.T) {
		var c captured
		srv := zendServer(t, http.StatusBadRequest,
			`{"statusCode":400,"message":"Invalid phone number +233240000001","error":"Bad Request"}`, &c)
		z := ZendSender{APIKey: "k", BaseURL: srv.URL}

		_, err := z.Send(t.Context(), Message{Phone: "+233240000001", Channel: ChannelSMS, Code: "482913"})
		if err == nil || !strings.Contains(err.Error(), "400") {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), "+233240000001") || strings.Contains(err.Error(), "482913") {
			t.Errorf("the error leaks the number or code: %v", err)
		}
	})

	t.Run("a 200 with no id is a failure", func(t *testing.T) {
		var c captured
		srv := zendServer(t, http.StatusOK, `{}`, &c)
		z := ZendSender{APIKey: "k", BaseURL: srv.URL}
		if _, err := z.Send(t.Context(), Message{Phone: "+233240000001", Channel: ChannelSMS, Code: "1"}); err == nil {
			t.Error("expected an error")
		}
	})
}
