package engine

import (
	"errors"
	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/internal/nearby"
)

func (e *Engine) routeNearbySender(h *enginesession.TransferHandle, control *nearby.Session, id nearby.Identity, source nearby.Source, req NearbySendRequest) (string, error) {
	directErr := nearby.ErrWiFiDirectUnavailable
	if source.Offer.PreferWiFiDirect {
		emitNearbyRoute(h, enginesession.StateConnecting, wifiDirectRoute)
		direct, err := control.OpenWiFiDirect(h.Ctx, id, e.nearby.wifiDirectProvider(), true)
		directErr = err
		if direct != nil {
			defer direct.Close()
			emitNearbyRoute(h, enginesession.StateTransferring, wifiDirectRoute)
			payloadErr := direct.SendPayload(h.Ctx, source, nearbyProgress(h, wifiDirectRoute))
			if payloadErr == nil {
				payloadErr = control.ConfirmWiFiDirectPayload(true)
			}
			return wifiDirectRoute, payloadErr
		}
		if !errors.Is(err, nearby.ErrWiFiDirectUnavailable) || h.Ctx.Err() != nil {
			return wifiDirectRoute, err
		}
	}
	data, relay, err := control.OpenLANSender(h.Ctx, id, !req.Relay.LocalOnly)
	if data != nil {
		defer data.Close()
		route := e.connectedDataRoute(control)
		emitNearbyRoute(h, enginesession.StateTransferring, route)
		return route, data.SendPayload(h.Ctx, source, nearbyProgress(h, route))
	}
	if err != nil && !errors.Is(err, nearby.ErrLANUnavailable) {
		return lanRoute, err
	}
	provider := e.nearby.wifiDirectProvider()
	if provider != nil {
		emitNearbyRoute(h, enginesession.StateConnecting, wifiDirectRoute)
	}
	var direct *nearby.Session
	if !source.Offer.PreferWiFiDirect {
		direct, directErr = control.OpenWiFiDirect(h.Ctx, id, provider, true)
	}
	if direct != nil {
		defer direct.Close()
		emitNearbyRoute(h, enginesession.StateTransferring, wifiDirectRoute)
		payloadErr := direct.SendPayload(h.Ctx, source, nearbyProgress(h, wifiDirectRoute))
		if payloadErr == nil {
			payloadErr = control.ConfirmWiFiDirectPayload(true)
		}
		return wifiDirectRoute, payloadErr
	}
	if !errors.Is(directErr, nearby.ErrWiFiDirectUnavailable) || h.Ctx.Err() != nil {
		return wifiDirectRoute, directErr
	}
	if relay {
		return nearbyRelayRoute, sendViaNearbyRelay(h, control, source, req.Text, req.Relay)
	}
	if provider == nil {
		return lanRoute, nearby.ErrLANUnavailable
	}
	return wifiDirectRoute, directErr
}

func (e *Engine) routeNearbyReceiver(h *enginesession.TransferHandle, control *nearby.Session, id nearby.Identity, offer nearby.Offer, config NearbyListenerConfig) (nearby.Received, string, error) {
	directErr := nearby.ErrWiFiDirectUnavailable
	prefer := offer.PreferWiFiDirect && control.WiFiDirect
	if prefer {
		emitNearbyRoute(h, enginesession.StateConnecting, wifiDirectRoute)
		direct, err := control.OpenWiFiDirect(h.Ctx, id, e.nearby.wifiDirectProvider(), false)
		directErr = err
		if direct != nil {
			defer direct.Close()
			emitNearbyRoute(h, enginesession.StateTransferring, wifiDirectRoute)
			received, err := direct.ReceivePayload(h.Ctx, offer, config.Destination, nearbyProgress(h, wifiDirectRoute))
			if err == nil {
				err = control.ConfirmWiFiDirectPayload(false)
			}
			return received, wifiDirectRoute, err
		}
		if !errors.Is(err, nearby.ErrWiFiDirectUnavailable) || h.Ctx.Err() != nil {
			return nearby.Received{}, wifiDirectRoute, err
		}
	}
	data, relay, err := control.OpenLANReceiver(h.Ctx, id, !config.Relay.LocalOnly, config.listenData)
	if data != nil {
		defer data.Close()
		route := e.connectedDataRoute(control)
		emitNearbyRoute(h, enginesession.StateTransferring, route)
		received, err := data.ReceivePayload(h.Ctx, offer, config.Destination, nearbyProgress(h, route))
		return received, route, err
	}
	if err != nil && !errors.Is(err, nearby.ErrLANUnavailable) {
		return nearby.Received{}, lanRoute, err
	}
	provider := e.nearby.wifiDirectProvider()
	if provider != nil {
		emitNearbyRoute(h, enginesession.StateConnecting, wifiDirectRoute)
	}
	var direct *nearby.Session
	if !prefer {
		direct, directErr = control.OpenWiFiDirect(h.Ctx, id, provider, false)
	}
	if direct != nil {
		defer direct.Close()
		emitNearbyRoute(h, enginesession.StateTransferring, wifiDirectRoute)
		received, err := direct.ReceivePayload(h.Ctx, offer, config.Destination, nearbyProgress(h, wifiDirectRoute))
		if err == nil {
			err = control.ConfirmWiFiDirectPayload(false)
		}
		return received, wifiDirectRoute, err
	}
	if !errors.Is(directErr, nearby.ErrWiFiDirectUnavailable) || h.Ctx.Err() != nil {
		return nearby.Received{}, wifiDirectRoute, directErr
	}
	if relay {
		received, err := receiveViaNearbyRelay(h, control, offer, config.Destination, config.Relay)
		return received, nearbyRelayRoute, err
	}
	if provider == nil {
		return nearby.Received{}, lanRoute, nearby.ErrLANUnavailable
	}
	return nearby.Received{}, wifiDirectRoute, directErr
}
