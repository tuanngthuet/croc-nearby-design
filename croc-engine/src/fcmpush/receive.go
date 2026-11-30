package fcmpush

import (
	"context"
	"encoding/json"
	fcmrecv "github.com/cpz/firebase_recv"
	"io"
	"log/slog"
)

type CredentialStore = fcmrecv.CredentialStore

// Receive keeps the unofficial MCS receiver inside the shared Croc engine.
func Receive(ctx context.Context, c Config, store CredentialStore, onToken func(string) error, onMessage func(map[string]string) error) error {
	client, err := fcmrecv.New(fcmrecv.Config{APIKey: c.APIKey, ProjectID: c.ProjectID, AppID: c.DesktopAppID, MessagingSenderID: c.SenderID, VAPIDKey: c.VAPIDKey},
		fcmrecv.WithCredentialStore(store), fcmrecv.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		fcmrecv.OnMessage(func(m fcmrecv.Message) error {
			data := m.Data
			if nested, ok := data["data"].(map[string]any); ok {
				data = nested
			}
			raw, _ := json.Marshal(data)
			var out map[string]string
			if json.Unmarshal(raw, &out) != nil {
				return nil
			}
			// Invalid or duplicate control must not tear down the MCS connection.
			// Croc's durable invitation outbox retries unacknowledged control.
			_ = onMessage(out)
			return nil
		}))
	if err != nil {
		return err
	}
	credentials, err := client.Register(ctx)
	if err != nil {
		return err
	}
	if err = onToken(credentials.FCMToken()); err != nil {
		return err
	}
	return client.Listen(ctx)
}
