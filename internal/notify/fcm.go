package notify

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	fcmScope    = "https://www.googleapis.com/auth/firebase.messaging"
	fcmURL      = "https://fcm.googleapis.com"
	fcmTimeout  = 10 * time.Second
	monthLayout = "2006-01"
)

// ErrDeadToken means the app was uninstalled or the token replaced.
var ErrDeadToken = errors.New("push: the device token is dead")

// RefusedError is a push that would fail the same way again.
type RefusedError struct{ Code string }

func (e *RefusedError) Error() string { return "push: refused: " + e.Code }

// Push is what goes to a phone. The app opens the right screen from the ids.
type Push struct {
	NotificationID, Type, Title, Body string
	ContributionID, Month             string // empty when they don't apply
}

// Sender pushes to one phone. Errors other than ErrDeadToken and
// RefusedError are worth another try, and never contain the token.
type Sender interface {
	Send(ctx context.Context, token string, p Push) error
}

// FCM sends through Firebase Cloud Messaging's HTTP v1 API, which reaches
// both Android and iOS.
type FCM struct {
	endpoint string
	client   *http.Client
}

// NewFCM reads a Firebase service account key, base64-encoded so it fits in
// one environment variable.
func NewFCM(credentials string) (*FCM, error) {
	key, err := base64.StdEncoding.DecodeString(credentials)
	if err != nil {
		return nil, errors.New("push: FCM_CREDENTIALS_BASE64 isn't base64")
	}
	var account struct {
		ProjectID string `json:"project_id"`
	}
	cfg, err := google.JWTConfigFromJSON(key, fcmScope)
	if err != nil || json.Unmarshal(key, &account) != nil || account.ProjectID == "" {
		return nil, errors.New("push: FCM_CREDENTIALS_BASE64 isn't a service account key")
	}
	// The same timeout covers fetching Google's access token.
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: fcmTimeout})
	client := cfg.Client(ctx)
	client.Timeout = fcmTimeout
	return newFCM(fcmURL, account.ProjectID, client), nil
}

func newFCM(base, project string, client *http.Client) *FCM {
	return &FCM{endpoint: base + "/v1/projects/" + project + "/messages:send", client: client}
}

// Send pushes one message.
func (f *FCM) Send(ctx context.Context, token string, p Push) error {
	data := map[string]string{"notificationId": p.NotificationID, "type": p.Type}
	if p.ContributionID != "" {
		data["contributionId"] = p.ContributionID
	}
	if p.Month != "" {
		data["month"] = p.Month
	}
	body, err := json.Marshal(map[string]any{"message": map[string]any{
		"token":        token,
		"notification": map[string]string{"title": p.Title, "body": p.Body},
		"data":         data,
		"apns":         map[string]any{"payload": map[string]any{"aps": map[string]string{"sound": "default"}}},
	}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("push: reading response: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return nil
	}

	// Keep only the codes. Google's message text can quote the request.
	var e struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	code := e.Error.Status
	for _, d := range e.Error.Details {
		if d.ErrorCode != "" {
			code = d.ErrorCode
		}
	}
	switch {
	case code == "UNREGISTERED":
		return ErrDeadToken
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 || resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("push: HTTP %d %s", resp.StatusCode, code)
	default:
		return &RefusedError{Code: fmt.Sprintf("HTTP %d %s", resp.StatusCode, code)}
	}
}
