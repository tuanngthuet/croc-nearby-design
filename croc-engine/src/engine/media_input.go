package engine

import (
	"errors"
	"github.com/schollz/croc/v11/src/croc"
)

// Remote input is scoped to the currently authenticated screen stream and is
// denied until the local host explicitly enables it. No extra socket is opened.
func (e *Engine) AllowRemoteControl(allow bool) error {
	m := e.mediaRuntime(true)
	if m == nil {
		return errors.New("no outgoing screen stream")
	}
	e.media.mu.Lock()
	m.stats.ControlAllowed = allow
	if !allow {
		m.inputs = nil
	}
	e.media.mu.Unlock()
	if err := m.connection.SendControl(croc.MediaControl{Type: "control", Allowed: allow}); err != nil {
		m.fail(err)
		return err
	}
	return nil
}
func (e *Engine) SendRemoteInput(events []croc.RemoteInput) error {
	m := e.mediaRuntime(false)
	if m == nil {
		return errors.New("no incoming screen stream")
	}
	if len(events) == 0 || len(events) > 64 {
		return errors.New("invalid input batch")
	}
	for _, event := range events {
		if err := event.Validate(); err != nil {
			return err
		}
	}
	e.media.mu.Lock()
	allowed := m.stats.ControlAllowed
	e.media.mu.Unlock()
	if !allowed {
		return errors.New("remote control has not been allowed by the host")
	}
	batch := append([]croc.RemoteInput(nil), events...)
	select {
	case m.outgoingInput <- batch:
		return nil
	default:
		err := errors.New("remote input queue is full")
		m.fail(err) // Stop media so the host releases any held keys/buttons.
		return err
	}
}
func (e *Engine) PollRemoteInput() []croc.RemoteInput {
	m := e.mediaRuntime(true)
	if m == nil {
		return nil
	}
	e.media.mu.Lock()
	defer e.media.mu.Unlock()
	if !m.stats.ControlAllowed {
		return nil
	}
	events := m.inputs
	m.inputs = nil
	return events
}

func (e *Engine) writeMediaInputs(m *mediaRuntime, connection *croc.MediaConnection) {
	for {
		select {
		case <-m.ctx.Done():
			return
		case batch := <-m.outgoingInput:
			e.media.mu.Lock()
			allowed := m.stats.ControlAllowed
			e.media.mu.Unlock()
			if !allowed {
				continue
			}
			if err := connection.SendControl(croc.MediaControl{Type: "input", Input: batch}); err != nil {
				m.fail(err)
				return
			}
		}
	}
}

func (e *Engine) SetMediaVideoFormat(format croc.MediaVideoFormat) error {
	if err := format.Validate(); err != nil {
		return err
	}
	m := e.mediaRuntime(true)
	if m == nil {
		return errors.New("no outgoing screen stream")
	}
	e.media.mu.Lock()
	m.stats.VideoWidth = format.Width
	m.stats.VideoHeight = format.Height
	e.media.mu.Unlock()
	return m.connection.SendControl(croc.MediaControl{Type: "format", Format: &format})
}
