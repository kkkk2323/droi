package sessionview

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/attachments"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func solidPhoto(t *testing.T, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 400))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func userPhotosMessage(id, text string, images []attachments.Image, textFirst bool) protocol.FactoryDroidMessage {
	var blocks []protocol.ContentBlock
	addText := func() {
		if text == "" {
			return
		}
		b, _ := protocol.NewContentBlock(map[string]any{"type": "text", "text": text})
		blocks = append(blocks, b)
	}
	addImages := func() {
		for _, img := range images {
			b, _ := protocol.NewContentBlock(map[string]any{"type": "image", "source": protocol.Base64ImageSource{
				Type: "base64", Data: img.Data, MediaType: protocol.Base64ImageSourceMediaType(img.MediaType),
			}})
			blocks = append(blocks, b)
		}
	}
	if textFirst {
		addText()
		addImages()
	} else {
		addImages()
		addText()
	}
	now := float64(time.Now().UnixMilli())
	return protocol.FactoryDroidMessage{ID: id, Role: protocol.MessageRoleUser, Content: blocks, CreatedAt: now, UpdatedAt: now}
}

// colorCentroids reports, per wanted colour, how many pixels match it and
// their x centroid in the rendered frame.
func colorCentroids(t *testing.T, img *image.RGBA, wanted []color.RGBA) ([]int, []float64) {
	t.Helper()
	counts := make([]int, len(wanted))
	sums := make([]float64, len(wanted))
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a < 0xc000 {
				continue
			}
			r8, g8, b8 := int(r>>8), int(g>>8), int(bl>>8)
			for i, c := range wanted {
				if absInt(r8-int(c.R)) <= 30 && absInt(g8-int(c.G)) <= 30 && absInt(b8-int(c.B)) <= 30 {
					counts[i]++
					sums[i] += float64(x)
				}
			}
		}
	}
	centroids := make([]float64, len(wanted))
	for i := range wanted {
		if counts[i] > 0 {
			centroids[i] = sums[i] / float64(counts[i])
		}
	}
	return counts, centroids
}

func checkPhotosInOrder(t *testing.T, h *harness, want []color.RGBA, step string) {
	t.Helper()
	counts, xs := colorCentroids(t, h.tt.Image(), want)
	minCount, maxCount := counts[0], counts[0]
	for i := range want {
		if counts[i] < 500 {
			t.Fatalf("%s: photo %d is not drawn enough (counts %v, centroids %v)", step, i, counts, xs)
		}
		minCount = min(minCount, counts[i])
		maxCount = max(maxCount, counts[i])
		if i > 0 && xs[i] <= xs[i-1] {
			t.Fatalf("%s: photos out of order: centroids %v have %d after %d (counts %v)", step, xs, i, i-1, counts)
		}
	}
	if maxCount > minCount*3/2 {
		t.Fatalf("%s: one photo fills another's place: counts %v, centroids %v", step, counts, xs)
	}
}

// The Daemon echoes a message with its pictures before its caption while the
// optimistic submit shows the caption first. The block ids are positional, so
// the same id holds different pictures before and after the echo.
func TestAUsersPicturesStayInOrderWhenTheirBlocksMove(t *testing.T) {
	h := newHarness(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
		Title: "Photos", Cwd: "/Users/dev/acme-web",
		Messages: []fakedaemon.Message{{Role: "user", Text: "Send the photos"}},
	}}})
	h.until("the Session loaded", func() bool { return h.ctl.Store().LoadState(h.v.ID()) == session.Loaded })

	colors := []color.RGBA{
		{R: 220, G: 30, B: 30, A: 255},
		{R: 30, G: 170, B: 60, A: 255},
		{R: 30, G: 80, B: 220, A: 255},
		{R: 235, G: 150, B: 20, A: 255},
	}
	images := make([]attachments.Image, len(colors))
	for i, c := range colors {
		images[i] = attachments.Image{
			ID:        "photo-" + string(rune('a'+i)),
			Name:      "photo.png",
			MediaType: "image/png",
			Data:      solidPhoto(t, c),
		}
	}

	const msgID, key, bubbleID = "m-photos", "send-photos", "b-photos"
	optimistic := userPhotosMessage(msgID, "Here are the four photos", images, true)
	h.ctl.Store().RegisterOptimisticSubmit(session.OptimisticSubmit{
		SessionID:         h.v.ID(),
		ExternalKey:       key,
		UserMessage:       optimistic,
		AssistantBubbleID: bubbleID,
	})
	h.until("the optimistic pictures", func() bool {
		for _, e := range h.v.entries {
			if e.ID == msgID {
				return len(e.Blocks) == len(images)+1 && e.Blocks[0].Kind == transcript.Text &&
					e.Blocks[1].Kind == transcript.Picture
			}
		}
		return false
	})
	h.frame()
	h.frame()
	checkPhotosInOrder(t, h, colors, "optimistic")

	confirmed := userPhotosMessage(msgID, "Here are the four photos", images, false)
	notifyStore(t, h.ctl.Store(), h.v.ID(), protocol.CreateMessageNotification{
		Type:      "create_message",
		RequestID: key,
		Message:   confirmed,
	})
	h.until("the echoed pictures", func() bool {
		for _, e := range h.v.entries {
			if e.ID == msgID {
				return len(e.Blocks) == len(images)+1 && e.Blocks[0].Kind == transcript.Picture &&
					e.Blocks[len(images)].Kind == transcript.Text
			}
		}
		return false
	})
	for range 3 {
		h.frame()
	}
	checkPhotosInOrder(t, h, colors, "echoed")
}
