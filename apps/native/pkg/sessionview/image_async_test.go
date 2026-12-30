package sessionview

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// asyncBlockDecodeWorkers occupies every decode worker until release is
// called, so tests can observe the UI before a picture arrives.
func asyncBlockDecodeWorkersCount(t *testing.T, count int) (release func()) {
	t.Helper()
	gate := make(chan struct{})
	started := make(chan struct{}, count)
	var once sync.Once
	var wg sync.WaitGroup
	wg.Add(count)
	for range count {
		enqueueImageDecode(func() {
			started <- struct{}{}
			<-gate
			wg.Done()
		}, false)
	}
	for range count {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(gate)
			t.Fatal("decode workers did not start")
		}
	}
	release = func() {
		once.Do(func() {
			close(gate)
			wg.Wait()
		})
	}
	t.Cleanup(release)
	return release
}

func asyncBlockDecodeWorkers(t *testing.T) (release func()) {
	t.Helper()
	return asyncBlockDecodeWorkersCount(t, imageDecodeWorkerCount)
}

// asyncDrainDecodeWorkers occupies every worker and returns once all of
// them reached the barrier, so earlier queued work has finished.
func asyncDrainDecodeWorkers(t *testing.T) {
	t.Helper()
	gate := make(chan struct{})
	started := make(chan struct{}, imageDecodeWorkerCount)
	var wg sync.WaitGroup
	wg.Add(imageDecodeWorkerCount)
	for range imageDecodeWorkerCount {
		enqueueImageDecode(func() {
			started <- struct{}{}
			<-gate
			wg.Done()
		}, false)
	}
	for range imageDecodeWorkerCount {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(gate)
			t.Fatal("decode workers did not drain")
		}
	}
	close(gate)
	wg.Wait()
}

func asyncEntryForColor(v *View, want [3]int) *artifactThumbEntry {
	for _, e := range v.thumbCache {
		if e.bm == nil {
			continue
		}
		info, ok := imgHeavyBitmapOf(e.bm)
		if ok && info.hasAvg && imgHeavyColorDist(info.avgR, info.avgG, info.avgB, want[0], want[1], want[2]) <= 60 {
			return e
		}
	}
	return nil
}

func asyncAllThumbsReady(v *View, count int) bool {
	if len(v.thumbCache) < count {
		return false
	}
	n := 0
	for _, e := range v.thumbCache {
		if e.bm == nil || e.bmRev != e.rev || e.failed || e.pendingRev != 0 {
			return false
		}
		n++
	}
	return n >= count
}

func asyncQueueEmpty() bool {
	imageDecode.mu.Lock()
	defer imageDecode.mu.Unlock()
	return len(imageDecode.high) == 0 && len(imageDecode.low) == 0
}

func asyncWaitQueueEmpty(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !asyncQueueEmpty() {
		if time.Now().After(deadline) {
			t.Fatal("decode queue did not drain")
		}
		time.Sleep(time.Millisecond)
	}
}

// Placeholders for the strip are reserved at once, off the UI thread work
// starts only when workers are free, and the decoded thumbnails are scaled
// to cover the 96x64 box at 2x without upscaling the original.
func TestArtifactThumbnailsDecodeOffMainAndScaled(t *testing.T) {
	colors := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 40, G: 180, B: 70, A: 255},
		{R: 50, G: 80, B: 220, A: 255},
	}
	dims := [][2]int{{640, 360}, {300, 500}, {150, 100}}
	fx := imgHeavyBuildCheck("async1", colors, dims)
	k := imgHeavyKit()
	release := asyncBlockDecodeWorkers(t)
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()

	imgHeavyWaitUntil(t, tt, "reserved placeholders", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) >= len(colors)
	})
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != len(colors) {
		t.Fatalf("placeholders = %d, want %d", len(buttons), len(colors))
	}
	firstBounds := buttons[0].Bounds
	if firstBounds.W != k.Px(96) || firstBounds.H != k.Px(64) {
		t.Fatalf("placeholder bounds = %v, want %vx%v", firstBounds, k.Px(96), k.Px(64))
	}
	entryCount := len(v.thumbCache)
	if entryCount != len(colors) {
		t.Fatalf("cache entries = %d, want %d", entryCount, len(colors))
	}
	for _, e := range v.thumbCache {
		if e.bm != nil || e.failed || e.pendingRev != e.rev || e.job == nil || e.job.canceled.Load() {
			t.Fatalf("thumbnail decoded while workers were blocked: %+v", e)
		}
		if st := e.state.Peek(); st.bm != nil || st.failed {
			t.Fatalf("placeholder state = %+v, want pending", st)
		}
	}
	if bms := imgHeavyCollectBitmaps(v); len(bms) != 0 {
		t.Fatalf("bitmaps decoded before workers ran: %d", len(bms))
	}
	// The same content must not be queued twice while it decodes.
	var first *artifactThumbEntry
	for _, e := range v.thumbCache {
		first = e
		break
	}
	jobBefore := first.job
	tw, th := artifactThumbTargets(k)
	again := v.artifactThumb(first.id, first.img, tw, th)
	if again != first || first.job == nil || first.job != jobBefore {
		t.Fatal("re-request replaced the pending entry")
	}
	if entryCount := len(v.thumbCache); entryCount != len(colors) {
		t.Fatalf("duplicate request grew cache to %d", entryCount)
	}

	release()
	imgHeavyWaitUntil(t, tt, "thumbnails ready", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, len(colors))
	})
	tt.Frame()
	buttons = imgHeavyVisiblePicButtons(tt)
	if len(buttons) != len(colors) {
		t.Fatalf("picture buttons = %d, want %d", len(buttons), len(colors))
	}
	if got := buttons[0].Bounds; got != firstBounds {
		t.Fatalf("picture moved layout: placeholder %v, picture %v", firstBounds, got)
	}
	seen := make([]bool, len(colors))
	for _, e := range v.thumbCache {
		info, ok := imgHeavyBitmapOf(e.bm)
		if !ok {
			t.Fatal("cached thumbnail has no bitmap")
		}
		matched := false
		for i := range colors {
			if imgHeavyColorDist(info.avgR, info.avgG, info.avgB, fx.avg[i][0], fx.avg[i][1], fx.avg[i][2]) > 60 {
				continue
			}
			matched = true
			seen[i] = true
			minW, minH := min(dims[i][0], 192), min(dims[i][1], 128)
			if info.w < minW || info.h < minH || info.w > dims[i][0] || info.h > dims[i][1] {
				t.Fatalf("thumbnail %d is %dx%d, want [%dx%d..%dx%d]", i, info.w, info.h, minW, minH, dims[i][0], dims[i][1])
			}
			if i == 0 && (info.w != 228 || info.h != 128) {
				t.Fatalf("640x360 thumbnail = %dx%d, want 228x128", info.w, info.h)
			}
			if i == 1 && (info.w != 192 || info.h != 320) {
				t.Fatalf("300x500 thumbnail = %dx%d, want 192x320", info.w, info.h)
			}
			if i == 2 && (info.w != 150 || info.h != 100) {
				t.Fatalf("small thumbnail = %dx%d, want original 150x100", info.w, info.h)
			}
		}
		if !matched {
			t.Fatal("thumbnail does not match any source picture")
		}
	}
	for i, ok := range seen {
		if !ok {
			t.Fatalf("no thumbnail found for picture %d", i)
		}
	}
}

// A content change keeps the old thumbnail on screen until the new picture
// decodes, and a picture that cannot decode leaves no blank box.
func TestArtifactContentChangeAndBadImage(t *testing.T) {
	colors := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 40, G: 180, B: 70, A: 255},
	}
	dims := [][2]int{{400, 300}, {300, 500}}
	fx := imgHeavyBuildCheck("async2", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "initial thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, len(colors))
	})
	tt.Frame()
	old := asyncEntryForColor(v, fx.avg[0])
	if old == nil || old.bm == nil {
		t.Fatal("initial red thumbnail not found")
	}
	oldBm, oldRev := old.bm, old.rev

	release := asyncBlockDecodeWorkers(t)
	newColor := color.RGBA{R: 40, G: 210, B: 220, A: 255}
	raw, b64 := imgHeavyPatternJPEG(9001, dims[0][0], dims[0][1], newColor)
	nr, ng, nb := imgHeavyDecodedAvg(raw)
	updated := imgHeavyCheckReplaceImage(fx, 2, b64)
	imgHeavyNotifyStore(t, ctl.Store(), fx.id, protocol.CreateMessageNotification{Type: "create_message", Message: updated})
	imgHeavyWaitUntil(t, tt, "new content pending", 5*time.Second, func() bool {
		e := v.thumbCache[old.id]
		return e == old && e.rev == oldRev+1 && e.pendingRev == e.rev && e.job != nil && e.bm == oldBm
	})
	dataBefore := tt.Image()
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != len(colors) {
		t.Fatalf("pending content hid a picture: %d buttons", len(buttons))
	}
	r, g, b, ok := imgHeavyRegionAvg(dataBefore, buttons[0].Bounds)
	if !ok || imgHeavyColorDist(r, g, b, fx.avg[0][0], fx.avg[0][1], fx.avg[0][2]) > 60 {
		t.Fatalf("old thumbnail not kept while new decodes: avg %d,%d,%d ok=%v", r, g, b, ok)
	}
	// Same new content requested again must keep one decode.
	jobBefore := old.job
	cur := v.thumbCache[old.id]
	if cur == nil {
		t.Fatal("updated entry vanished")
	}
	if again := v.artifactThumb(cur.id, cur.img, 192, 128); again != cur || cur.job != jobBefore {
		t.Fatal("pending content change was queued twice")
	}

	release()
	imgHeavyWaitUntil(t, tt, "changed thumbnail", 5*time.Second, func() bool {
		e := v.thumbCache[old.id]
		if e == nil || e.bmRev != e.rev || e.bm == nil || e.bm == oldBm {
			return false
		}
		buttons := imgHeavyVisiblePicButtons(tt)
		if len(buttons) != len(colors) {
			return false
		}
		r, g, b, ok := imgHeavyRegionAvg(tt.Image(), buttons[0].Bounds)
		return ok && imgHeavyColorDist(r, g, b, nr, ng, nb) <= 55
	})

	bad := imgHeavyCheckReplaceImage(fx, 4, base64.StdEncoding.EncodeToString([]byte("not an image")))
	imgHeavyNotifyStore(t, ctl.Store(), fx.id, protocol.CreateMessageNotification{Type: "create_message", Message: bad})
	imgHeavyWaitUntil(t, tt, "bad image fails", 5*time.Second, func() bool {
		for _, e := range v.thumbCache {
			if e.failed && e.bm == nil && e.rev >= 2 {
				return true
			}
		}
		return false
	})
	for range 4 {
		tt.Frame()
	}
	frame := tt.Image()
	buttons = imgHeavyVisiblePicButtons(tt)
	if len(buttons) == 0 {
		t.Fatal("all pictures vanished after one bad update")
	}
	for i, btn := range buttons {
		r, g, b, ok := imgHeavyRegionAvg(frame, btn.Bounds)
		if !ok {
			t.Fatalf("bad image button %d has no area", i)
		}
		if imgHeavyColorDist(r, g, b, nr, ng, nb) > 60 && imgHeavyRegionRange(frame, btn.Bounds) < 20 {
			t.Fatalf("bad image left a blank box: avg %d,%d,%d range %d", r, g, b, imgHeavyRegionRange(frame, btn.Bounds))
		}
	}
}

func TestArtifactInitialBadImageLeavesNoBox(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("asyncbad", colors, dims)
	fx.msgs[2] = imgHeavyCheckReplaceImage(fx, 2, base64.StdEncoding.EncodeToString([]byte("not an image")))
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "initial bad image fails", 5*time.Second, func() bool {
		for _, e := range v.thumbCache {
			if e.failed && e.bm == nil {
				return true
			}
		}
		return false
	})
	tt.Frame()
	if n := imgHeavyCountPicButtons(tt); n != 0 {
		t.Fatalf("initial bad image left %d picture boxes", n)
	}
	if n := len(imgHeavyCollectBitmaps(v)); n != 0 {
		t.Fatalf("initial bad image created %d bitmaps", n)
	}
}

// Enlarging decodes the original off the UI thread, ignores a late result
// after the dialog closes or another picture opens, and drops the full
// bitmap when the dialog closes.
func TestArtifactZoomAsyncFullAndLateResults(t *testing.T) {
	colors := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 40, G: 180, B: 70, A: 255},
	}
	dims := [][2]int{{400, 300}, {640, 360}}
	fx := imgHeavyBuildCheck("async3", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "thumbnails for zoom", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, len(colors))
	})
	tt.Frame()
	e0 := asyncEntryForColor(v, fx.avg[0])
	e1 := asyncEntryForColor(v, fx.avg[1])
	if e0 == nil || e1 == nil {
		t.Fatal("thumbnail entries for zoom not found")
	}
	release := asyncBlockDecodeWorkers(t)
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) < 2 {
		t.Fatalf("visible picture buttons = %d", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "zoom opens with thumbnail", 5*time.Second, func() bool {
		return v.Zoomed()
	})
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image"); !ok {
		t.Fatal("enlarged image dialog not found")
	}
	if st := v.zoomImgSig.Peek(); st.bm == nil || st.bm != e0.bm {
		t.Fatalf("zoom did not show the thumbnail while full decodes: %+v", st)
	}
	if len(v.fullJobs) != 1 || v.zoomJob == nil {
		t.Fatalf("full decode jobs = %d, zoomJob=%v", len(v.fullJobs), v.zoomJob)
	}
	job0 := v.zoomJob
	if v.zoomJob.gen.Load() == 0 {
		t.Fatal("pending full decode has no active generation")
	}
	// Asking for the same picture again reuses the pending decode.
	v.zoomArtifact(e0.id, "Picture from Script", e0)
	if len(v.fullJobs) != 1 || v.zoomJob != job0 {
		t.Fatalf("same picture started another decode: jobs=%d same=%v", len(v.fullJobs), v.zoomJob == job0)
	}
	// Opening another picture before the first finishes cancels and drops
	// the first decode; a queued one never starts.
	v.zoomArtifact(e1.id, "Picture from Script", e1)
	if len(v.fullJobs) != 1 || v.zoomJob == job0 || !job0.canceled.Load() || job0.gen.Load() != 0 || v.fullJobs[job0.key] != nil {
		t.Fatalf("switching picture did not cancel and drop the old decode: jobs=%d oldCanceled=%v oldGen=%d", len(v.fullJobs), job0.canceled.Load(), job0.gen.Load())
	}
	release()
	imgHeavyWaitUntil(t, tt, "second picture full resolution", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == dims[1][0] && h == dims[1][1]
	})
	imgHeavyWaitUntil(t, tt, "current full decode settles", 5*time.Second, func() bool {
		return len(v.fullJobs) == 0
	})
	for range 3 {
		tt.Frame()
	}
	for _, bm := range imgHeavyCollectBitmaps(v, tt) {
		if bm.w == dims[0][0] && bm.h == dims[0][1] {
			t.Fatalf("late first picture bitmap reached the view: %dx%d", bm.w, bm.h)
		}
	}
	// The full-res bitmap shown is the second picture's decoded original.
	var full *imgHeavyBitmap
	for _, bm := range imgHeavyCollectBitmaps(v, tt) {
		if bm.w == dims[1][0] && bm.h == dims[1][1] && len(bm.pix) >= 4 {
			b := bm
			full = &b
			break
		}
	}
	if full == nil {
		t.Fatal("second picture full-res bitmap not found")
	}
	orig, _, err := image.Decode(bytes.NewReader(fx.raw[1]))
	if err != nil {
		t.Fatal(err)
	}
	for iy := range 5 {
		y := iy * (dims[1][1] - 1) / 4
		for ix := range 5 {
			x := ix * (dims[1][0] - 1) / 4
			off := (y*dims[1][0] + x) * 4
			r, g, bl, _ := orig.At(x, y).RGBA()
			if d := imgHeavyColorDist(int(full.pix[off]), int(full.pix[off+1]), int(full.pix[off+2]), int(r>>8), int(g>>8), int(bl>>8)); d > 16 {
				t.Fatalf("full-res pixel (%d,%d) differs by %d", x, y, d)
			}
		}
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if v.Zoomed() {
		t.Fatal("Escape did not close the enlarged picture")
	}
	if st := v.zoomImgSig.Peek(); st.bm != nil || st.label != "" {
		t.Fatalf("zoom state retained after close: %+v", st)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		found := false
		for _, bm := range imgHeavyCollectBitmaps(v, tt) {
			if bm.w == dims[0][0] && bm.h == dims[0][1] || bm.w == dims[1][0] && bm.h == dims[1][1] {
				found = true
				break
			}
		}
		if !found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("full-res bitmap remained after closing the dialog")
		}
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
}

// A panicking thumbnail decoder becomes a failed decode: the worker keeps
// running, the next picture still decodes, and the failed picture clears its
// pending state instead of leaving a placeholder forever.
func TestArtifactThumbDecodePanicBecomesFailure(t *testing.T) {
	colors := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 40, G: 180, B: 70, A: 255},
	}
	dims := [][2]int{{400, 300}, {300, 500}}
	fx := imgHeavyBuildCheck("asyncpanic", colors, dims)
	k := imgHeavyKit()
	asyncDrainDecodeWorkers(t)
	orig := scaledBitmapDecoder
	var calls atomic.Int64
	started := make(chan struct{})
	proceed := make(chan struct{})
	var proceedOnce sync.Once
	scaledBitmapDecoder = func(raw []byte, maxSide int) (*ui.Bitmap, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-proceed
			panic("thumbnail decoder panic")
		}
		return orig(raw, maxSide)
	}
	openProceed := func() { proceedOnce.Do(func() { close(proceed) }) }
	releaseWorkers := asyncBlockDecodeWorkersCount(t, imageDecodeWorkerCount-1)
	defer func() {
		openProceed()
		releaseWorkers()
		asyncDrainDecodeWorkers(t)
		scaledBitmapDecoder = orig
	}()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "placeholders for panicking decode", 5*time.Second, func() bool {
		return imgHeavyCountPicButtons(tt) == len(colors)
	})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("thumbnail decoder did not start")
	}
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != len(colors) {
		t.Fatalf("visible placeholders = %d, want %d", len(buttons), len(colors))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	if v.zoomPending == nil {
		t.Fatal("click before the thumbnail finished was not queued")
	}
	openProceed()
	imgHeavyWaitUntil(t, tt, "panicking thumb failed and next decoded", 5*time.Second, func() bool {
		failed, ready := false, false
		for _, e := range v.thumbCache {
			if e.failed && e.bm == nil && e.job == nil && e.pendingRev == 0 && e.pendingW == 0 && e.pendingH == 0 {
				failed = true
			}
			if e.bm != nil && e.bmRev == e.rev && !e.failed && e.pendingRev == 0 {
				ready = true
			}
		}
		return failed && ready
	})
	if calls.Load() < 2 {
		t.Fatalf("decoder calls = %d, want at least 2", calls.Load())
	}
	for range 3 {
		tt.Frame()
	}
	if v.Zoomed() {
		t.Fatal("panicked thumbnail opened the enlarge dialog")
	}
	if v.zoomPending != nil {
		t.Fatal("panicked thumbnail kept a pending enlarge click")
	}
	if n := imgHeavyCountPicButtons(tt); n != 1 {
		t.Fatalf("visible pictures after panicked thumbnail = %d, want 1", n)
	}
}

// A panicking full decoder keeps the thumbnail dialog open and lets the next
// full decode run.
func TestArtifactFullDecodePanicKeepsThumbnail(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("asyncfullpanic", colors, dims)
	k := imgHeavyKit()
	asyncDrainDecodeWorkers(t)
	orig := fullBitmapDecoder
	var calls atomic.Int64
	fullBitmapDecoder = func(raw []byte) (*ui.Bitmap, error) {
		if calls.Add(1) == 1 {
			panic("full decoder panic")
		}
		return orig(raw)
	}
	defer func() {
		asyncDrainDecodeWorkers(t)
		fullBitmapDecoder = orig
	}()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "thumbnail for full panic", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 1 {
		t.Fatalf("visible pictures = %d, want 1", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "dialog before full panic", 5*time.Second, func() bool {
		return v.Zoomed()
	})
	thumb := v.zoomImgSig.Peek().bm
	imgHeavyWaitUntil(t, tt, "panicked full decode applied", 5*time.Second, func() bool {
		return v.zoomJob == nil && v.zoomSettled && len(v.fullJobs) == 0
	})
	tt.Frame()
	if !v.Zoomed() || v.zoomImgSig.Peek().bm != thumb {
		t.Fatal("panicked full decode did not keep the thumbnail dialog open")
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image"); !ok {
		t.Fatal("enlarged image dialog disappeared after full decode panic")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	buttons = imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 1 {
		t.Fatalf("visible pictures after close = %d, want 1", len(buttons))
	}
	b = buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "full picture after panic", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == dims[0][0] && h == dims[0][1]
	})
	if calls.Load() < 2 {
		t.Fatalf("full decoder calls = %d, want at least 2", calls.Load())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
}

func asyncJPEGWithHeaderSize(t *testing.T, w, h int) []byte {
	t.Helper()
	raw, _ := imgHeavyPatternJPEG(17, 16, 16, color.RGBA{R: 120, G: 160, B: 200, A: 255})
	for i := 2; i+9 <= len(raw); {
		if raw[i] != 0xff {
			break
		}
		marker := raw[i+1]
		if marker == 0xda {
			break
		}
		size := int(binary.BigEndian.Uint16(raw[i+2:]))
		if size < 2 || i+2+size > len(raw) {
			break
		}
		if marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc {
			raw[i+5], raw[i+6] = byte(h>>8), byte(h)
			raw[i+7], raw[i+8] = byte(w>>8), byte(w)
			return raw
		}
		i += 2 + size
	}
	t.Fatal("jpeg has no SOF segment")
	return nil
}

func asyncAllocBytes(fn func()) uint64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A tiny file that announces enormous dimensions is refused before decoding,
// with small allocation in both the thumbnail and full-size paths.
func TestArtifactOverLimitImageIsRefusedCheaply(t *testing.T) {
	cases := []struct {
		name string
		w, h int
	}{
		{name: "just_over", w: 8193, h: 8192},
		{name: "huge_header", w: 65535, h: 65535},
	}
	const allocLimit = 1 << 20
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := asyncJPEGWithHeaderSize(t, c.w, c.h)
			if len(raw) > 4<<10 {
				t.Fatalf("test file = %d bytes, want a small file", len(raw))
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil || cfg.Width != c.w || cfg.Height != c.h {
				t.Fatalf("header size = %dx%d (%v), want %dx%d", cfg.Width, cfg.Height, err, c.w, c.h)
			}
			img := transcript.Image{MediaType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(raw)}
			var bm *ui.Bitmap
			var ok bool
			thumbAlloc := asyncAllocBytes(func() {
				bm, _, _, ok = decodeArtifactThumb(img, 192, 128, &thumbDecodeJob{})
			})
			if ok || bm != nil {
				t.Fatal("over-limit thumbnail decoded")
			}
			if thumbAlloc > allocLimit {
				t.Fatalf("over-limit thumbnail allocated %d bytes, want <= %d", thumbAlloc, allocLimit)
			}
			var full *ui.Bitmap
			fullAlloc := asyncAllocBytes(func() {
				full = decodeFullBitmap(img, &fullDecodeJob{})
			})
			if full != nil {
				t.Fatal("over-limit full picture decoded")
			}
			if fullAlloc > allocLimit {
				t.Fatalf("over-limit full picture allocated %d bytes, want <= %d", fullAlloc, allocLimit)
			}
			t.Logf("%dx%d file bytes=%d thumbnail alloc=%d full alloc=%d", c.w, c.h, len(raw), thumbAlloc, fullAlloc)
		})
	}
}

// Closing the dialog cancels a queued full decode and drops it from fullJobs,
// so the canceled decode never starts; opening the same picture again shows
// the full picture.
func TestArtifactZoomCloseCancelsQueuedFullDecode(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("asyncclosequeued", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "thumbnail for close cancel", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	asyncDrainDecodeWorkers(t)
	orig := fullBitmapDecoder
	var calls atomic.Int64
	fullBitmapDecoder = func(raw []byte) (*ui.Bitmap, error) {
		calls.Add(1)
		return orig(raw)
	}
	releaseWorkers := asyncBlockDecodeWorkers(t)
	defer func() {
		releaseWorkers()
		asyncDrainDecodeWorkers(t)
		fullBitmapDecoder = orig
	}()
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 1 {
		t.Fatalf("visible pictures = %d, want 1", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "dialog with queued full decode", 5*time.Second, func() bool {
		return v.Zoomed()
	})
	job := v.zoomJob
	if job == nil || len(v.fullJobs) != 1 || job.canceled.Load() {
		t.Fatalf("queued full decode state: job=%v jobs=%d canceled=%v", job, len(v.fullJobs), job != nil && job.canceled.Load())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if v.Zoomed() {
		t.Fatal("Escape did not close the dialog")
	}
	if !job.canceled.Load() || job.gen.Load() != 0 || len(v.fullJobs) != 0 || v.zoomJob != nil {
		t.Fatalf("close left the full decode: canceled=%v gen=%d jobs=%d zoomJob=%v", job.canceled.Load(), job.gen.Load(), len(v.fullJobs), v.zoomJob)
	}
	if st := v.zoomImgSig.Peek(); st.bm != nil || st.label != "" {
		t.Fatalf("zoom state retained after close: %+v", st)
	}
	releaseWorkers()
	asyncDrainDecodeWorkers(t)
	for range 3 {
		tt.Frame()
	}
	if calls.Load() != 0 {
		t.Fatalf("canceled queued full decode started %d times", calls.Load())
	}
	buttons = imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 1 {
		t.Fatalf("visible pictures after close = %d, want 1", len(buttons))
	}
	b = buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "full picture after reopen", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == dims[0][0] && h == dims[0][1]
	})
	if calls.Load() < 1 {
		t.Fatal("reopened picture did not start a full decode")
	}
	imgHeavyWaitUntil(t, tt, "reopened full decode settles", 5*time.Second, func() bool {
		return v.zoomJob == nil && len(v.fullJobs) == 0
	})
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if v.Zoomed() {
		t.Fatal("Escape did not close the reopened dialog")
	}
}

// Switching to another picture cancels and drops the first queued full decode
// so only the new picture decodes.
func TestArtifactZoomSwitchCancelsQueuedFullDecode(t *testing.T) {
	colors := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 40, G: 180, B: 70, A: 255},
	}
	dims := [][2]int{{400, 300}, {640, 360}}
	fx := imgHeavyBuildCheck("asyncswitchqueued", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "thumbnails for switch cancel", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, len(colors))
	})
	tt.Frame()
	e0 := asyncEntryForColor(v, fx.avg[0])
	e1 := asyncEntryForColor(v, fx.avg[1])
	if e0 == nil || e1 == nil {
		t.Fatal("thumbnail entries for switch not found")
	}
	asyncDrainDecodeWorkers(t)
	orig := fullBitmapDecoder
	var calls atomic.Int64
	fullBitmapDecoder = func(raw []byte) (*ui.Bitmap, error) {
		calls.Add(1)
		return orig(raw)
	}
	releaseWorkers := asyncBlockDecodeWorkers(t)
	defer func() {
		releaseWorkers()
		asyncDrainDecodeWorkers(t)
		fullBitmapDecoder = orig
	}()
	v.zoomArtifact(e0.id, "Picture from Script", e0)
	job0 := v.zoomJob
	if job0 == nil || len(v.fullJobs) != 1 {
		t.Fatalf("first full decode not queued: jobs=%d", len(v.fullJobs))
	}
	v.zoomArtifact(e1.id, "Picture from Script", e1)
	if len(v.fullJobs) != 1 || v.zoomJob == job0 || !job0.canceled.Load() || job0.gen.Load() != 0 || v.fullJobs[job0.key] != nil {
		t.Fatalf("switch left the first decode: jobs=%d canceled=%v gen=%d", len(v.fullJobs), job0.canceled.Load(), job0.gen.Load())
	}
	releaseWorkers()
	imgHeavyWaitUntil(t, tt, "second full picture after switch", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == dims[1][0] && h == dims[1][1]
	})
	asyncDrainDecodeWorkers(t)
	if calls.Load() != 1 {
		t.Fatalf("full decoder calls after switch = %d, want 1", calls.Load())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
}

// A full decode that already started may finish after the dialog closes, but
// its bitmap never reaches the view.
func TestArtifactZoomCloseDropsStartedFullDecode(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("asyncclosestarted", colors, dims)
	k := imgHeavyKit()
	asyncDrainDecodeWorkers(t)
	orig := fullBitmapDecoder
	started := make(chan struct{})
	proceed := make(chan struct{})
	var startedOnce, proceedOnce sync.Once
	fullBitmapDecoder = func(raw []byte) (*ui.Bitmap, error) {
		startedOnce.Do(func() { close(started) })
		<-proceed
		return orig(raw)
	}
	openProceed := func() { proceedOnce.Do(func() { close(proceed) }) }
	defer func() {
		openProceed()
		asyncDrainDecodeWorkers(t)
		fullBitmapDecoder = orig
	}()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "thumbnail for started close", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 1 {
		t.Fatalf("visible pictures = %d, want 1", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "dialog before started close", 5*time.Second, func() bool {
		return v.Zoomed()
	})
	job := v.zoomJob
	if job == nil {
		t.Fatal("full decode job missing")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("full decode did not start")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if v.Zoomed() {
		t.Fatal("Escape did not close the dialog")
	}
	if !job.canceled.Load() || job.gen.Load() != 0 || len(v.fullJobs) != 0 || v.zoomJob != nil {
		t.Fatalf("close left the started full decode: canceled=%v gen=%d jobs=%d", job.canceled.Load(), job.gen.Load(), len(v.fullJobs))
	}
	openProceed()
	asyncDrainDecodeWorkers(t)
	for range 4 {
		tt.Frame()
	}
	if v.Zoomed() {
		t.Fatal("dialog reopened after a closed full decode finished")
	}
	if st := v.zoomImgSig.Peek(); st.bm != nil || st.label != "" {
		t.Fatalf("late full decode reached the zoom state: %+v", st)
	}
	for _, bm := range imgHeavyCollectBitmaps(v, tt) {
		if bm.w == dims[0][0] && bm.h == dims[0][1] {
			t.Fatalf("late full bitmap reached the view: %dx%d", bm.w, bm.h)
		}
	}
}

// Release and unmount cancel queued image work and reject late results, and
// leaving a view starts no lingering goroutines.
func TestImageWorkStopsOnRelease(t *testing.T) {
	colors := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 40, G: 180, B: 70, A: 255},
		{R: 50, G: 80, B: 220, A: 255},
		{R: 230, G: 185, B: 40, A: 255},
	}
	dims := [][2]int{{400, 300}, {320, 400}, {500, 300}, {300, 300}}
	fx := imgHeavyBuildCheck("async4", colors, dims)
	k := imgHeavyKit()
	// Warm the shared worker pool before taking the goroutine baseline.
	warm := asyncBlockDecodeWorkers(t)
	warm()
	time.Sleep(5 * time.Millisecond)
	baseG := runtime.NumGoroutine()

	release := asyncBlockDecodeWorkers(t)
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	imgHeavyWaitUntil(t, tt, "release placeholders", 5*time.Second, func() bool {
		return imgHeavyCountPicButtons(tt) >= len(colors)
	})
	oldEpoch := v.imageWorkEpoch()
	var thumbJobs []*thumbDecodeJob
	for _, e := range v.thumbCache {
		if e.job != nil {
			thumbJobs = append(thumbJobs, e.job)
		}
	}
	if len(thumbJobs) != len(colors) {
		t.Fatalf("pending thumb jobs = %d, want %d", len(thumbJobs), len(colors))
	}
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) == 0 {
		t.Fatal("no placeholder to open")
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	if v.Zoomed() || v.zoomPending == nil {
		t.Fatal("clicking before the size is known did not wait for it")
	}

	v.Release()
	if v.imageWorkEpoch() == oldEpoch {
		t.Fatal("Release did not advance the image work epoch")
	}
	for _, j := range thumbJobs {
		if !j.canceled.Load() {
			t.Fatal("Release left a queued thumbnail job live")
		}
	}
	if len(v.thumbCache) != 0 || len(v.fullJobs) != 0 || v.zoomJob != nil || v.zoomPending != nil {
		t.Fatalf("Release kept image work: thumbs=%d full=%d", len(v.thumbCache), len(v.fullJobs))
	}
	if v.zoomOpenSig.Peek() || v.zoomImgSig.Peek().bm != nil {
		t.Fatal("Release kept the enlarged picture open")
	}
	v.imageMu.Lock()
	queued := len(v.imageResults)
	v.imageMu.Unlock()
	if queued != 0 {
		t.Fatalf("Release kept %d queued image results", queued)
	}
	v.deliverImageResult(imageResult{kind: imageResultThumb, epoch: oldEpoch, id: "stale", rev: 1})
	v.imageMu.Lock()
	queued = len(v.imageResults)
	v.imageMu.Unlock()
	if queued != 0 {
		t.Fatal("a pre-Release result was queued")
	}
	for range 5 {
		tt.Frame()
	}
	if n := imgHeavyCountPicButtons(tt); n != 0 {
		t.Fatalf("after Release %d picture buttons remain", n)
	}
	if bms := imgHeavyCollectBitmaps(v); len(bms) != 0 {
		t.Fatalf("after Release %d bitmaps remain", len(bms))
	}
	release()
	asyncWaitQueueEmpty(t)
	tt.Close()
	ctl.Close()

	// A full-resolution enlargement still queued when Release arrives is
	// canceled too, after its dialog opened from the thumbnail.
	ctl2, v2, tt2 := imgHeavyStartCheck(t, fx, k)
	imgHeavyWaitUntil(t, tt2, "thumbnails for release zoom", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v2, len(colors))
	})
	tt2.Frame()
	release2 := asyncBlockDecodeWorkers(t)
	buttons = imgHeavyVisiblePicButtons(tt2)
	if len(buttons) == 0 {
		t.Fatal("no thumbnail to enlarge")
	}
	b = buttons[0].Bounds
	tt2.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt2.Frame()
	fullJob := v2.zoomJob
	if !v2.Zoomed() || fullJob == nil || len(v2.fullJobs) != 1 {
		t.Fatalf("zoom job not pending: zoomed=%v jobs=%d", v2.Zoomed(), len(v2.fullJobs))
	}
	fullEpoch := v2.imageWorkEpoch()
	v2.Release()
	if !fullJob.canceled.Load() {
		t.Fatal("Release left a queued enlargement job live")
	}
	if len(v2.fullJobs) != 0 || v2.zoomJob != nil || v2.zoomOpenSig.Peek() || v2.zoomImgSig.Peek().bm != nil {
		t.Fatal("Release kept the enlargement open or pending")
	}
	v2.deliverImageResult(imageResult{kind: imageResultFull, epoch: fullEpoch, failed: true, fullJob: fullJob})
	v2.imageMu.Lock()
	queued = len(v2.imageResults)
	v2.imageMu.Unlock()
	if queued != 0 {
		t.Fatal("a pre-Release enlargement result was queued")
	}
	release2()
	asyncWaitQueueEmpty(t)
	tt2.Close()
	ctl2.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		runtime.GC()
		if runtime.NumGoroutine() <= baseG {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutines after Release: %d, baseline %d", runtime.NumGoroutine(), baseG)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestImageWorkStopsOnUnmount(t *testing.T) {
	colors := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 40, G: 180, B: 70, A: 255},
	}
	dims := [][2]int{{400, 300}, {300, 500}}
	fx := imgHeavyBuildCheck("async5", colors, dims)
	k := imgHeavyKit()
	warm := asyncBlockDecodeWorkers(t)
	warm()
	time.Sleep(5 * time.Millisecond)
	baseG := runtime.NumGoroutine()

	release := asyncBlockDecodeWorkers(t)
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	imgHeavyWaitUntil(t, tt, "unmount placeholders", 5*time.Second, func() bool {
		return imgHeavyCountPicButtons(tt) >= len(colors)
	})
	oldEpoch := v.imageWorkEpoch()
	var jobs []*thumbDecodeJob
	for _, e := range v.thumbCache {
		if e.job == nil {
			t.Fatalf("entry has no pending job: %+v", e)
		}
		jobs = append(jobs, e.job)
	}
	tt.Close()
	if v.imageWorkEpoch() == oldEpoch {
		t.Fatal("unmount did not advance the image work epoch")
	}
	for _, j := range jobs {
		if !j.canceled.Load() {
			t.Fatal("unmount left a queued thumbnail job live")
		}
	}
	for _, e := range v.thumbCache {
		if e.pendingRev != 0 || e.job != nil {
			t.Fatalf("unmount kept pending state: %+v", e)
		}
	}
	release()
	asyncWaitQueueEmpty(t)
	time.Sleep(10 * time.Millisecond)
	for _, e := range v.thumbCache {
		if e.bm != nil || e.bmRev != 0 {
			t.Fatalf("a late result wrote after unmount: %+v", e)
		}
	}
	v.deliverImageResult(imageResult{kind: imageResultThumb, epoch: oldEpoch, id: "stale", rev: 2})
	v.imageMu.Lock()
	queued := len(v.imageResults)
	v.imageMu.Unlock()
	if queued != 0 {
		t.Fatal("a pre-unmount result was queued")
	}
	v.Release()
	ctl.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		runtime.GC()
		if runtime.NumGoroutine() <= baseG {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutines after unmount: %d, baseline %d", runtime.NumGoroutine(), baseG)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func asyncDialogBounds(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	a, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image")
	if !ok {
		t.Fatal("enlarged image dialog not found")
	}
	return a.Bounds
}

func asyncDialogImageBounds(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	a, ok := tt.AccessByRole(ui.RoleImage, label)
	if !ok {
		t.Fatalf("enlarged image %q not found", label)
	}
	return a.Bounds
}

func asyncSameBounds(a, b ui.Rect) bool {
	diff := func(x, y float32) bool {
		if x > y {
			return x-y < 0.01
		}
		return y-x < 0.01
	}
	return diff(a.X, b.X) && diff(a.Y, b.Y) && diff(a.W, b.W) && diff(a.H, b.H)
}

// The enlarge dialog has its final bounds from the first frame, with the
// thumbnail scaled up inside, and keeps them when the original arrives.
func TestArtifactEnlargeDialogKeepsFinalBounds(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("stable1", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "thumbnail for bounds", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	entry := asyncEntryForColor(v, fx.avg[0])
	if entry == nil || entry.bm == nil || entry.origW != 400 || entry.origH != 300 {
		t.Fatalf("entry size = %dx%d, bitmap=%v", entry.origW, entry.origH, entry.bm)
	}
	release := asyncBlockDecodeWorkers(t)
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 1 {
		t.Fatalf("visible buttons = %d", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "dialog opens at final size", 5*time.Second, func() bool {
		return v.Zoomed()
	})
	tt.Frame()
	first := asyncDialogBounds(t, tt)
	firstImage := asyncDialogImageBounds(t, tt, "Picture from Script")
	if firstImage.W != 400 || firstImage.H != 300 {
		t.Fatalf("dialog opened at %vx%v, want final 400x300", firstImage.W, firstImage.H)
	}
	st := v.zoomImgSig.Peek()
	if st.origW != 400 || st.origH != 300 || st.bm != entry.bm {
		t.Fatalf("dialog state while original decodes = orig %dx%d bm=%p thumb=%p", st.origW, st.origH, st.bm, entry.bm)
	}
	if w, h := st.bm.Size(); w != 192 || h != 144 {
		t.Fatalf("thumbnail shown in dialog = %dx%d, want 192x144", w, h)
	}
	release()
	imgHeavyWaitUntil(t, tt, "original in dialog", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == 400 && h == 300
	})
	tt.Frame()
	after := asyncDialogBounds(t, tt)
	afterImage := asyncDialogImageBounds(t, tt, "Picture from Script")
	if !asyncSameBounds(first, after) || !asyncSameBounds(firstImage, afterImage) {
		t.Fatalf("dialog jumped from %v (%v) to %v (%v) when the original arrived", first, firstImage, after, afterImage)
	}
}

// A click before the original's size is known waits for the known size
// rather than opening with bounds that jump later.
func TestArtifactClickBeforeSizeKnownWaitsForFinalSize(t *testing.T) {
	colors := []color.RGBA{{R: 40, G: 180, B: 70, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("stable2", colors, dims)
	k := imgHeavyKit()
	release := asyncBlockDecodeWorkers(t)
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "placeholder for pending click", 5*time.Second, func() bool {
		return imgHeavyCountPicButtons(tt) == 1
	})
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 1 {
		t.Fatalf("visible buttons = %d", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	if v.Zoomed() {
		t.Fatal("dialog opened before the original size was known")
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image"); ok {
		t.Fatal("dialog rendered before the original size was known")
	}
	if v.zoomPending == nil {
		t.Fatal("click before size was known was dropped")
	}
	release()
	imgHeavyWaitUntil(t, tt, "dialog opens after size known", 5*time.Second, func() bool {
		return v.Zoomed()
	})
	tt.Frame()
	bounds := asyncDialogImageBounds(t, tt, "Picture from Script")
	if bounds.W != 400 || bounds.H != 300 {
		t.Fatalf("dialog opened at %vx%v, want final 400x300", bounds.W, bounds.H)
	}
}

// If the original cannot decode, the dialog stays open showing the
// thumbnail; every dialog opens only after its picture is available.
func TestArtifactFailedOriginalKeepsThumbnail(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("stable3", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "thumbnail for failed original", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	release := asyncBlockDecodeWorkers(t)
	buttons := imgHeavyVisiblePicButtons(tt)
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "dialog with thumbnail", 5*time.Second, func() bool {
		return v.Zoomed()
	})
	thumb := v.zoomImgSig.Peek().bm
	job := v.zoomJob
	if thumb == nil || job == nil {
		t.Fatal("dialog did not open with a pending full decode")
	}
	v.deliverImageResult(imageResult{
		kind: imageResultFull, epoch: v.imageWorkEpoch(), failed: true, fullJob: job,
	})
	imgHeavyWaitUntil(t, tt, "failed full result applied", 3*time.Second, func() bool {
		return v.zoomJob == nil && v.zoomSettled && len(v.fullJobs) == 0
	})
	tt.Frame()
	if !v.Zoomed() {
		t.Fatal("failed original closed a dialog that has a thumbnail")
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image"); !ok {
		t.Fatal("dialog with thumbnail disappeared after original failed")
	}
	if v.zoomImgSig.Peek().bm != thumb {
		t.Fatal("dialog lost its thumbnail after original failed")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	release()
}

// A click that waits for the picture's size is dropped when the view
// unmounts; returning must not open the dialog by itself.
func TestArtifactPendingClickDroppedOnUnmount(t *testing.T) {
	colors := []color.RGBA{{R: 40, G: 180, B: 70, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("stable7", colors, dims)
	k := imgHeavyKit()
	release := asyncBlockDecodeWorkers(t)
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	imgHeavyWaitUntil(t, tt, "placeholder for unmount click", 5*time.Second, func() bool {
		return imgHeavyCountPicButtons(tt) == 1
	})
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 1 {
		t.Fatalf("visible buttons = %d", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	if v.Zoomed() || v.zoomPending == nil {
		t.Fatal("click before size was known was not queued")
	}
	tt.Close()
	if v.zoomPending != nil {
		t.Fatal("unmount kept the pending click")
	}
	tt2 := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, imgHeavyWindowW, imgHeavyWindowH, ui.TesterOptions{Now: imgHeavyNowFixed()})
	defer func() {
		tt2.Close()
		v.Release()
		ctl.Close()
	}()
	release()
	imgHeavyWaitUntil(t, tt2, "thumbnail decodes after remount", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	for range 3 {
		tt2.Frame()
	}
	if v.Zoomed() {
		t.Fatal("returning opened the enlarge dialog by itself")
	}
	if _, ok := tt2.AccessByRole(ui.RoleDialog, "Enlarged image"); ok {
		t.Fatal("enlarge dialog rendered after remount")
	}
}

// One interactive picture element spans placeholder and picture, keeping
// focus and its click handler; a picture that fails leaves no box and no
// unexpected focus target.
func TestArtifactPlaceholderKeepsElementAndFocus(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("stable5", colors, dims)
	k := imgHeavyKit()
	release := asyncBlockDecodeWorkers(t)
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "focusable placeholder", 5*time.Second, func() bool {
		return imgHeavyCountPicButtons(tt) == 1
	})
	if err := tt.Focus("Picture from Script"); err != nil {
		t.Fatalf("focus placeholder: %v", err)
	}
	if !tt.Focused("Picture from Script") {
		t.Fatal("placeholder did not take focus")
	}
	buttons := imgHeavyVisiblePicButtons(tt)
	before := buttons[0].Bounds
	release()
	imgHeavyWaitUntil(t, tt, "picture replaces placeholder", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	if !tt.Focused("Picture from Script") {
		t.Fatal("picture arrival lost keyboard focus")
	}
	var found []ui.AccessInfo
	for _, a := range tt.AccessAll() {
		if strings.HasPrefix(a.Name, "Picture from") {
			found = append(found, a)
		}
	}
	if len(found) != 1 {
		t.Fatalf("accessible picture elements = %d, want 1", len(found))
	}
	pic := found[0]
	if pic.Role != ui.RoleButton || !pic.Focusable || !pic.Focused || pic.Description != "Click to enlarge" {
		t.Fatalf("picture accessibility = %+v", pic)
	}
	if !asyncSameBounds(before, pic.Bounds) {
		t.Fatalf("picture bounds moved from %v to %v", before, pic.Bounds)
	}
	if err := tt.Click("Picture from Script"); err != nil {
		t.Fatalf("click after swap: %v", err)
	}
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "click handler survives swap", 3*time.Second, func() bool {
		return v.Zoomed()
	})
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	t.Run("failed focused picture", func(t *testing.T) {
		fx := imgHeavyBuildCheck("stable5b", colors, dims)
		fx.msgs[2] = imgHeavyCheckReplaceImage(fx, 2, base64.StdEncoding.EncodeToString([]byte("not an image")))
		k := imgHeavyKit()
		release := asyncBlockDecodeWorkers(t)
		ctl, v, tt := imgHeavyStartCheck(t, fx, k)
		defer func() {
			tt.Close()
			v.Release()
			ctl.Close()
		}()
		imgHeavyWaitUntil(t, tt, "failed placeholder", 5*time.Second, func() bool {
			return imgHeavyCountPicButtons(tt) == 1
		})
		if err := tt.Focus("Picture from Script"); err != nil {
			t.Fatalf("focus failed placeholder: %v", err)
		}
		if !tt.Focused("Picture from Script") {
			t.Fatal("failed placeholder did not take focus")
		}
		release()
		imgHeavyWaitUntil(t, tt, "failed picture hidden", 5*time.Second, func() bool {
			for _, e := range v.thumbCache {
				if e.failed && e.bm == nil {
					return true
				}
			}
			return false
		})
		for range 3 {
			tt.Frame()
		}
		if n := imgHeavyCountPicButtons(tt); n != 0 {
			t.Fatalf("failed focused picture left %d boxes", n)
		}
		if tt.Focused("Picture from Script") {
			t.Fatal("focus stayed on the hidden picture")
		}
		for _, a := range tt.AccessAll() {
			if a.Focused {
				t.Fatalf("focus landed on %+v after the picture failed", a)
			}
		}
	})
}

// Unmounting while an enlargement's original is decoding, then mounting
// again, restarts the decode instead of leaving the thumbnail blurry.
func TestArtifactEnlargeResumesAfterRemount(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("stable6", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	imgHeavyWaitUntil(t, tt, "thumbnail for remount", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	release := asyncBlockDecodeWorkers(t)
	buttons := imgHeavyVisiblePicButtons(tt)
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "dialog before unmount", 5*time.Second, func() bool {
		return v.Zoomed()
	})
	tt.Frame()
	firstBounds := asyncDialogBounds(t, tt)
	thumb := v.zoomImgSig.Peek().bm
	oldJob := v.zoomJob
	if thumb == nil || oldJob == nil {
		t.Fatal("dialog did not open with a pending original")
	}
	tt.Close()
	if !oldJob.canceled.Load() {
		t.Fatal("unmount left the original decode live")
	}
	if len(v.fullJobs) != 0 || v.zoomJob != nil || v.zoomSettled || v.zoomSrc == nil {
		t.Fatalf("unmount state: jobs=%d zoomJob=%v settled=%v src=%v", len(v.fullJobs), v.zoomJob, v.zoomSettled, v.zoomSrc)
	}
	if !v.zoomOpenSig.Peek() || v.zoomImgSig.Peek().bm != thumb {
		t.Fatal("unmount lost the open enlargement or its thumbnail")
	}

	tt2 := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, imgHeavyWindowW, imgHeavyWindowH, ui.TesterOptions{Now: imgHeavyNowFixed()})
	defer func() {
		tt2.Close()
		v.Release()
		ctl.Close()
	}()
	tt2.Frame()
	if v.zoomJob == nil || len(v.fullJobs) != 1 || v.zoomJob == oldJob {
		t.Fatalf("remount did not restart the original decode: job=%v jobs=%d", v.zoomJob, len(v.fullJobs))
	}
	imgHeavyWaitUntil(t, tt2, "dialog after remount", 5*time.Second, func() bool {
		_, ok := tt2.AccessByRole(ui.RoleDialog, "Enlarged image")
		return ok && v.Zoomed()
	})
	if got := asyncDialogBounds(t, tt2); !asyncSameBounds(firstBounds, got) {
		t.Fatalf("remounted dialog bounds %v, want %v", got, firstBounds)
	}
	if v.zoomImgSig.Peek().bm != thumb {
		t.Fatal("remounted dialog lost its thumbnail while original decodes")
	}
	release()
	imgHeavyWaitUntil(t, tt2, "original after remount", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == 400 && h == 300
	})
	tt2.Frame()
	if got := asyncDialogBounds(t, tt2); !asyncSameBounds(firstBounds, got) {
		t.Fatalf("remounted dialog jumped from %v to %v", firstBounds, got)
	}
}

// A larger thumbnail requested after a text-size change must be decoded
// again after unmounting cancels that decode; the old bitmap must not make
// the larger target count as done.
func TestArtifactLargerThumbnailResumesAfterUnmount(t *testing.T) {
	colors := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("stable8", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	oldClosed := false
	defer func() {
		if !oldClosed {
			tt.Close()
		}
	}()
	imgHeavyWaitUntil(t, tt, "initial thumbnail", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	var entry *artifactThumbEntry
	for _, e := range v.thumbCache {
		entry = e
	}
	if entry == nil || entry.bm == nil {
		t.Fatal("initial thumbnail not cached")
	}
	oldBm := entry.bm
	oldW, oldH := entry.targetW, entry.targetH
	oldSizeW, oldSizeH := oldBm.Size()
	largeK := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize("largest"), 1)
	tw, th := artifactThumbTargets(largeK)
	if tw <= oldW || th <= oldH {
		t.Fatalf("large text targets %dx%d did not grow past %dx%d", tw, th, oldW, oldH)
	}
	release := asyncBlockDecodeWorkers(t)
	again := v.artifactThumb(entry.id, entry.img, tw, th)
	if again != entry || entry.pendingRev != entry.rev || entry.job == nil {
		t.Fatal("larger thumbnail decode was not queued")
	}
	if entry.bm != oldBm {
		t.Fatal("old thumbnail was dropped before larger one was ready")
	}
	tt.Close()
	oldClosed = true

	v.env.Kit = func() *kit.Kit { return largeK }
	tt2 := ui.NewTesterWith(func() {
		largeK.BindTheme()
		v.Build(nil)
	}, imgHeavyWindowW, imgHeavyWindowH, ui.TesterOptions{Now: imgHeavyNowFixed()})
	defer func() {
		tt2.Close()
		v.Release()
		ctl.Close()
	}()
	tt2.Frame()
	if entry.pendingRev != entry.rev || entry.job == nil {
		t.Fatalf("remount treated old %dx%d bitmap as satisfying %dx%d target", entry.targetW, entry.targetH, tw, th)
	}
	if entry.bm != oldBm {
		t.Fatal("remount dropped the old thumbnail before the larger decode")
	}
	release()
	imgHeavyWaitUntil(t, tt2, "larger thumbnail", 5*time.Second, func() bool {
		if entry.bm == nil || entry.bm == oldBm || entry.bmRev != entry.rev {
			return false
		}
		w, h := entry.bm.Size()
		return w > oldSizeW || h > oldSizeH
	})
	tt2.Frame()
	if entry.targetW != tw || entry.targetH != th {
		t.Fatalf("larger bitmap target recorded as %dx%d, want %dx%d", entry.targetW, entry.targetH, tw, th)
	}
}

// A failed larger thumbnail decode keeps the old bitmap and counts the
// failed size as done for the same content, until a still larger one is asked.
func TestArtifactFailedLargerThumbnailCountsAsDone(t *testing.T) {
	colors := []color.RGBA{{R: 40, G: 180, B: 70, A: 255}}
	dims := [][2]int{{400, 300}}
	fx := imgHeavyBuildCheck("stable9", colors, dims)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "initial thumbnail for failed upgrade", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1)
	})
	tt.Frame()
	var entry *artifactThumbEntry
	for _, e := range v.thumbCache {
		entry = e
	}
	if entry == nil || entry.bm == nil {
		t.Fatal("initial thumbnail not cached")
	}
	oldBm := entry.bm
	oldW, oldH := entry.targetW, entry.targetH
	largeK := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize("largest"), 1)
	tw, th := artifactThumbTargets(largeK)
	if tw <= oldW || th <= oldH {
		t.Fatalf("large text targets %dx%d did not grow past %dx%d", tw, th, oldW, oldH)
	}
	release := asyncBlockDecodeWorkers(t)
	v.artifactThumb(entry.id, entry.img, tw, th)
	job := entry.job
	if job == nil || entry.pendingRev != entry.rev {
		t.Fatal("larger thumbnail decode was not queued")
	}
	v.deliverImageResult(imageResult{
		kind: imageResultThumb, epoch: v.imageWorkEpoch(), id: entry.id, rev: entry.rev,
		targetW: tw, targetH: th, failed: true, thumbJob: job,
	})
	imgHeavyWaitUntil(t, tt, "failed larger decode applied", 3*time.Second, func() bool {
		return entry.pendingRev == 0 && entry.job == nil
	})
	tt.Frame()
	if entry.bm != oldBm {
		t.Fatal("failed larger decode dropped the old thumbnail")
	}
	if entry.targetW != oldW || entry.targetH != oldH {
		t.Fatalf("failed larger decode recorded target %dx%d, want old %dx%d", entry.targetW, entry.targetH, oldW, oldH)
	}
	if entry.failed {
		t.Fatal("failed larger decode marked the entry failed with an old bitmap")
	}
	if entry.pendingW != 0 || entry.pendingH != 0 {
		t.Fatalf("failed larger decode left pending target %dx%d", entry.pendingW, entry.pendingH)
	}
	if entry.failedW != tw || entry.failedH != th {
		t.Fatalf("failed larger decode recorded failure %dx%d, want %dx%d", entry.failedW, entry.failedH, tw, th)
	}
	job.canceled.Store(true)
	for i := 0; i < 3; i++ {
		if again := v.artifactThumb(entry.id, entry.img, tw, th); again != entry || entry.pendingRev != 0 || entry.job != nil {
			t.Fatalf("rebuild %d queued the same failed decode again", i)
		}
	}
	if entry.pendingW != 0 || entry.pendingH != 0 || entry.failedW != tw || entry.failedH != th {
		t.Fatalf("rebuilds changed entry state: pending %dx%d failed %dx%d", entry.pendingW, entry.pendingH, entry.failedW, entry.failedH)
	}
	biggerW, biggerH := tw+32, th+24
	if again := v.artifactThumb(entry.id, entry.img, biggerW, biggerH); again != entry || entry.pendingRev != entry.rev || entry.job == nil || entry.job == job {
		t.Fatal("a still larger target did not start a new decode")
	}
	release()
}

func asyncWithEXIFOrientation(raw []byte, orient uint16) []byte {
	var tiff bytes.Buffer
	tiff.WriteString("Exif\x00\x00")
	tiff.Write([]byte{'M', 'M'})
	tiff.Write([]byte{0, 42, 0, 0, 0, 8})
	tiff.Write([]byte{0, 1})
	tiff.Write([]byte{0x01, 0x12})
	tiff.Write([]byte{0, 3})
	tiff.Write([]byte{0, 0, 0, 1})
	tiff.Write([]byte{0, byte(orient)})
	tiff.Write([]byte{0, 0})
	tiff.Write([]byte{0, 0, 0, 0})
	payload := tiff.Bytes()
	size := len(payload) + 2
	out := make([]byte, 0, len(raw)+4+len(payload))
	out = append(out, raw[:2]...)
	out = append(out, 0xff, 0xe1, byte(size>>8), byte(size))
	out = append(out, payload...)
	out = append(out, raw[2:]...)
	return out
}

func TestArtifactThumbnailSizingAndEXIF(t *testing.T) {
	cases := []struct {
		w, h, targetW, targetH, want int
	}{
		{640, 360, 192, 128, 228},
		{400, 300, 192, 128, 192},
		{300, 500, 192, 128, 320},
		{150, 100, 192, 128, 150},
		{2048, 1152, 192, 128, 228},
		{1000, 100, 192, 128, 1000},
		{4000, 200, 192, 128, 2560},
	}
	for _, c := range cases {
		if got := thumbMaxSide(c.w, c.h, c.targetW, c.targetH); got != c.want {
			t.Errorf("thumbMaxSide(%d,%d,%d,%d) = %d, want %d", c.w, c.h, c.targetW, c.targetH, got, c.want)
		}
	}
	k := imgHeavyKit()
	if tw, th := artifactThumbTargets(k); tw != 192 || th != 128 {
		t.Fatalf("default thumbnail targets = %dx%d, want 192x128", tw, th)
	}
	large := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize("largest"), 1)
	tw, th := artifactThumbTargets(large)
	if float32(tw) < 2*large.Px(96) || float32(th) < 2*large.Px(64) {
		t.Fatalf("large text thumbnail targets = %dx%d, need %.0fx%.0f", tw, th, 2*large.Px(96), 2*large.Px(64))
	}
	if tw <= 192 || th <= 128 {
		t.Fatalf("larger text did not enlarge thumbnail targets: %dx%d", tw, th)
	}

	raw, _ := imgHeavyPatternJPEG(7, 400, 300, color.RGBA{R: 220, G: 50, B: 50, A: 255})
	raw = asyncWithEXIFOrientation(raw, 6)
	if o := jpegExifOrientation(raw); o != 6 {
		t.Fatalf("EXIF orientation = %d, want 6", o)
	}
	img := transcript.Image{MediaType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(raw)}
	bm, origW, origH, ok := decodeArtifactThumb(img, 192, 128, &thumbDecodeJob{})
	if !ok || bm == nil {
		t.Fatal("EXIF thumbnail failed to decode")
	}
	if origW != 300 || origH != 400 {
		t.Fatalf("EXIF upright size = %dx%d, want 300x400", origW, origH)
	}
	w, h := bm.Size()
	if w != 192 || h != 256 {
		t.Fatalf("EXIF thumbnail = %dx%d, want upright 192x256", w, h)
	}
	canceled := &thumbDecodeJob{}
	canceled.canceled.Store(true)
	if bm, _, _, ok := decodeArtifactThumb(img, 192, 128, canceled); ok || bm != nil {
		t.Fatal("canceled decode returned a bitmap")
	}
	bad := transcript.Image{MediaType: "image/jpeg", Data: base64.StdEncoding.EncodeToString([]byte("not an image"))}
	if bm, _, _, ok := decodeArtifactThumb(bad, 192, 128, &thumbDecodeJob{}); ok || bm != nil {
		t.Fatal("invalid image decoded")
	}
}
