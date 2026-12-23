package identity

import (
	"context"
	"log/slog"
	"sync"

	"github.com/nyaruka/phonenumbers"
)

// Channel is how a code is delivered.
type Channel string

// Delivery channels: SMS for Ghana numbers, WhatsApp for everyone else.
const (
	ChannelSMS      Channel = "sms"
	ChannelWhatsApp Channel = "whatsapp"
)

// channelFor picks SMS for +233 numbers and WhatsApp for the rest.
func channelFor(e164 string) Channel {
	num, err := phonenumbers.Parse(e164, "")
	if err == nil && phonenumbers.GetRegionCodeForNumber(num) == "GH" {
		return ChannelSMS
	}
	return ChannelWhatsApp
}

// Message is one code to deliver.
type Message struct {
	Phone   string
	Channel Channel
	Code    string
}

// Sender delivers codes. It returns the provider's message id when there is one.
type Sender interface {
	Send(ctx context.Context, m Message) (providerID string, err error)
}

// LogSender writes codes to the log instead of sending them. Development
// only: config refuses it anywhere else.
type LogSender struct{ Logger *slog.Logger }

// Send logs the code.
func (s LogSender) Send(_ context.Context, m Message) (string, error) {
	s.Logger.Warn("development OTP (not sent)", "phone", m.Phone, "channel", m.Channel, "code", m.Code)
	return "", nil
}

// FakeSender records messages for tests.
type FakeSender struct {
	mu   sync.Mutex
	Sent []Message
	Err  error
}

// Send records the message, or returns Err.
func (f *FakeSender) Send(_ context.Context, m Message) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return "", f.Err
	}
	f.Sent = append(f.Sent, m)
	return "fake-" + m.Code[:2], nil
}

// Last returns the most recent message.
func (f *FakeSender) Last() Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.Sent) == 0 {
		return Message{}
	}
	return f.Sent[len(f.Sent)-1]
}
