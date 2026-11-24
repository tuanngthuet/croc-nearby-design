package mcs

import (
	"fmt"
	"strconv"

	"google.golang.org/protobuf/proto"

	"github.com/cpz/firebase_recv/internal/pb"
)

type LoginConfig struct {
	AndroidID     uint64
	SecurityToken uint64
	ChromeVersion string   // bare "94.0.4606.51"
	PersistentIDs []string // unacked, replayed in received_persistent_id
	HeartbeatMS   int      // server heartbeat interval ms; <=0 omits heartbeat_stat
}

func BuildLoginRequest(c LoginConfig) *pb.LoginRequest {
	androidStr := strconv.FormatUint(c.AndroidID, 10)
	authService := pb.LoginRequest_ANDROID_ID
	lr := &pb.LoginRequest{
		Id:                   proto.String(c.ChromeVersion),
		Domain:               proto.String("mcs.android.com"),
		User:                 proto.String(androidStr),
		Resource:             proto.String(androidStr),
		AuthToken:            proto.String(strconv.FormatUint(c.SecurityToken, 10)),
		DeviceId:             proto.String("android-" + fmt.Sprintf("%x", c.AndroidID)),
		AuthService:          &authService,
		NetworkType:          proto.Int32(1),
		UseRmq2:              proto.Bool(true),
		AdaptiveHeartbeat:    proto.Bool(false),
		Setting:              []*pb.Setting{{Name: proto.String("new_vc"), Value: proto.String("1")}},
		ReceivedPersistentId: c.PersistentIDs,
	}
	if c.HeartbeatMS > 0 {
		lr.HeartbeatStat = &pb.HeartbeatStat{
			Ip:         proto.String(""),
			Timeout:    proto.Bool(true),
			IntervalMs: proto.Int32(int32(c.HeartbeatMS)),
		}
	}
	return lr
}
