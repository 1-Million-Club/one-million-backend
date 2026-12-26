package notify

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFCM(t *testing.T) {
	var status int
	var reply string
	var got struct {
		Message struct {
			Token        string            `json:"token"`
			Notification map[string]string `json:"notification"`
			Data         map[string]string `json:"data"`
		} `json:"message"`
	}
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()
	f := newFCM(srv.URL, "onemc-test", srv.Client())
	send := func(code int, body string) error {
		status, reply = code, body
		return f.Send(t.Context(), "secret-token", Push{NotificationID: "n1", Type: TypeBoard, Title: "T", Body: "B", Month: "2027-03"})
	}

	if err := send(200, `{"name":"projects/x/messages/1"}`); err != nil {
		t.Fatal(err)
	}
	m := got.Message
	if path != "/v1/projects/onemc-test/messages:send" || m.Token != "secret-token" || m.Notification["title"] != "T" ||
		m.Data["notificationId"] != "n1" || m.Data["month"] != "2027-03" || len(m.Data) != 3 {
		t.Errorf("sent %s %+v", path, m)
	}

	if err := send(404, `{"error":{"status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`); !errors.Is(err, ErrDeadToken) {
		t.Errorf("unregistered: %v", err)
	}
	var refused *RefusedError
	err := send(400, `{"error":{"status":"INVALID_ARGUMENT","message":"bad secret-token"}}`)
	if !errors.As(err, &refused) || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("bad request: %v", err)
	}
	for _, code := range []int{401, 429, 500, 503} {
		if err := send(code, `not json`); err == nil || errors.As(err, &refused) || errors.Is(err, ErrDeadToken) {
			t.Errorf("%d should be tried again: %v", code, err)
		}
	}
}

func TestNewFCM_BadKey(t *testing.T) {
	for _, bad := range []string{"%%%", base64.StdEncoding.EncodeToString([]byte(`{"type":"service_account"}`))} {
		if _, err := NewFCM(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
