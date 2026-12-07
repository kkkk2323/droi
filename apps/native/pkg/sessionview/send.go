package sessionview

import (
	"strings"
	"time"

	"github.com/google/uuid"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/attachments"
)

// Send sends a message with its images, or queues it with placement while a
// turn runs; an idle send (placement "") shows at once as an optimistic
// message. It scrolls the transcript to its end, and a failure shows as
// the composer's error.
func (v *View) Send(text string, images []attachments.Image, placement protocol.QueuePlacement) {
	v.SendWithFailure(text, images, placement, nil)
}

// SendWithFailure is Send with an optional callback invoked on the UI thread if
// submitting the message fails.
func (v *View) SendWithFailure(text string, images []attachments.Image, placement protocol.QueuePlacement, onFail func()) {
	ctl := v.env.Controller
	trimmed := strings.TrimSpace(text)
	if ctl == nil || trimmed == "" && len(images) == 0 {
		return
	}
	v.SetErr("")
	v.mu.Lock()
	v.sendGen++
	gen := v.sendGen
	v.mu.Unlock()
	requestID, messageID := uuid.NewString(), uuid.NewString()
	var content []protocol.ContentBlock
	if trimmed != "" {
		b, _ := protocol.NewContentBlock(map[string]any{"type": "text", "text": trimmed})
		content = append(content, b)
	}
	sources := make([]protocol.Base64ImageSource, len(images))
	for i, img := range images {
		sources[i] = protocol.Base64ImageSource{Type: "base64", Data: img.Data, MediaType: protocol.Base64ImageSourceMediaType(img.MediaType)}
		b, _ := protocol.NewContentBlock(map[string]any{"type": "image", "source": sources[i]})
		content = append(content, b)
	}
	if placement == "" {
		now := float64(time.Now().UnixMilli())
		ctl.Store().RegisterOptimisticSubmit(session.OptimisticSubmit{
			SessionID:         v.id,
			ExternalKey:       requestID,
			UserMessage:       protocol.FactoryDroidMessage{ID: messageID, Role: protocol.MessageRoleUser, Content: content, CreatedAt: now, UpdatedAt: now},
			AssistantBubbleID: uuid.NewString(),
			OnError:           func(err error) { v.failGen(gen, err) },
		})
	}
	v.ScrollToLatest()
	p := protocol.AddUserMessageParams{SessionID: v.id, Text: trimmed, MessageID: messageID, QueuePlacement: placement}
	if len(sources) > 0 {
		p.Images = sources
	}
	go func() {
		if _, err := ctl.AddUserMessage(droid.WithRequestID(v.env.Ctx, requestID), p); err != nil {
			if placement == "" {
				ctl.Store().CancelOptimisticSubmit(requestID)
			}
			v.failGen(gen, err)
			if onFail != nil {
				v.postUI(onFail)
			}
		}
	}()
}

func (v *View) failGen(gen uint64, err error) {
	if err == nil {
		return
	}
	v.mu.Lock()
	stale := v.sendGen != gen
	if !stale {
		v.errMsg = err.Error()
	}
	v.mu.Unlock()
	if stale {
		return
	}
	v.postUI(func() {
		v.mu.Lock()
		ok := v.sendGen == gen
		v.mu.Unlock()
		if ok {
			v.syncErr()
		}
	})
}

// Fail shows err as the composer's error. Any goroutine.
func (v *View) Fail(err error) {
	if err == nil {
		return
	}
	msg := err.Error()
	v.mu.Lock()
	v.errMsg = msg
	v.mu.Unlock()
	v.postUI(func() { v.syncErr() })
}

// Err is the composer's error line, "" for none. Reactive when read in a binding.
func (v *View) Err() string { return v.errSig.Get() }

// SetErr sets the composer's error line; "" clears it. UI thread only.
func (v *View) SetErr(msg string) {
	v.mu.Lock()
	v.errMsg = msg
	v.mu.Unlock()
	v.errSig.Set(msg)
}

// Interrupt stops the Session's running turn.
func (v *View) Interrupt() {
	ctl := v.env.Controller
	if ctl == nil {
		return
	}
	go func() { _ = ctl.InterruptSession(v.env.Ctx, v.id) }()
}
