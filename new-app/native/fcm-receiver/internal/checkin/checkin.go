// Package checkin performs the GCM device check-in.
package checkin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/cpz/firebase_recv/internal/pb"
	"google.golang.org/protobuf/proto"
)

// Client sends check-in requests to the GCM check-in endpoint.
type Client struct {
	http    *http.Client
	url     string
	retries int
}

func New(h *http.Client, url string, retries int) *Client {
	return &Client{http: h, url: url, retries: retries}
}

// Do runs check-in. When id/tok are non-zero (re-checkin), they are set on the
// request to reuse the existing virtual device. Returns androidId, securityToken.
func (c *Client) Do(ctx context.Context, id, tok uint64) (uint64, uint64, error) {
	req := buildRequest(id, tok)
	body, err := proto.Marshal(req)
	if err != nil {
		return 0, 0, err
	}
	var lastErr error
	for attempt := 0; attempt < c.retries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Second)
		}
		out, err := c.post(ctx, body)
		if err != nil {
			lastErr = err
			continue
		}
		androidID, securityToken := out.GetAndroidId(), out.GetSecurityToken()
		if androidID == 0 || securityToken == 0 {
			lastErr = errors.New("checkin: response missing android id or security token")
			continue
		}
		return androidID, securityToken, nil
	}
	return 0, 0, lastErr
}

func (c *Client) post(ctx context.Context, body []byte) (*pb.AndroidCheckinResponse, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("checkin: unexpected status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var out pb.AndroidCheckinResponse
	if err := proto.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func buildRequest(id, tok uint64) *pb.AndroidCheckinRequest {
	chromeVersion := "94.0.4606.51"
	platform := pb.ChromeBuildProto_PLATFORM_LINUX
	channel := pb.ChromeBuildProto_CHANNEL_STABLE
	deviceType := pb.DeviceType_DEVICE_CHROME_BROWSER
	version := int32(3)
	userSerial := int32(0)

	req := &pb.AndroidCheckinRequest{
		UserSerialNumber: &userSerial,
		Version:          &version,
		Checkin: &pb.AndroidCheckinProto{
			Type: &deviceType,
			ChromeBuild: &pb.ChromeBuildProto{
				Platform:      &platform,
				Channel:       &channel,
				ChromeVersion: &chromeVersion,
			},
		},
	}
	if id != 0 {
		signedID := int64(id)
		req.Id = &signedID
		req.SecurityToken = &tok
	}
	return req
}
