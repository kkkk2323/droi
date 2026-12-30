package sessionview

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// Image-heavy Sessions show many artifact thumbnails at once. Decoding them
// must stay off the UI thread, and the strip keeps only scaled thumbnails
// until a picture is enlarged.
const (
	imageDecodeWorkerCount = 4
	// imageDecodeMaxPixels matches ui/netimage's limit; a small file can
	// declare enormous dimensions and make a decoder allocate gigabytes.
	imageDecodeMaxPixels = 64 << 20
)

var errImageTooLarge = errors.New("image dimensions exceed the pixel limit")

// imagePixelsWithinLimit reports whether w×h fits imageDecodeMaxPixels
// without overflowing.
func imagePixelsWithinLimit(w, h int) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	return int64(w) <= int64(imageDecodeMaxPixels)/int64(h)
}

// DecodeImageBitmap decodes data after checking its declared dimensions
// against imageDecodeMaxPixels, so a small file cannot make the decoder
// allocate gigabytes.
func DecodeImageBitmap(data []byte) (bm *ui.Bitmap, err error) {
	defer func() {
		if r := recover(); r != nil {
			bm, err = nil, fmt.Errorf("decode image: %v", r)
		}
	}()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if !imagePixelsWithinLimit(cfg.Width, cfg.Height) {
		return nil, errImageTooLarge
	}
	return fullBitmapDecoder(data)
}

// Decoders are variables so tests can inject a panic, a pause or a call count.
var (
	scaledBitmapDecoder = ui.DecodeBitmapScaled
	fullBitmapDecoder   = ui.DecodeBitmap
)

type imageDecodeQueue struct {
	once sync.Once
	mu   sync.Mutex
	cond *sync.Cond
	high []func()
	low  []func()
}

var imageDecode = imageDecodeQueue{}

func enqueueImageDecode(task func(), urgent bool) {
	imageDecode.once.Do(func() {
		imageDecode.cond = sync.NewCond(&imageDecode.mu)
		for range imageDecodeWorkerCount {
			go imageDecodeWorker()
		}
	})
	imageDecode.mu.Lock()
	if urgent {
		imageDecode.high = append(imageDecode.high, task)
	} else {
		imageDecode.low = append(imageDecode.low, task)
	}
	imageDecode.mu.Unlock()
	imageDecode.cond.Signal()
}

func imageDecodeWorker() {
	for {
		imageDecode.mu.Lock()
		for len(imageDecode.high) == 0 && len(imageDecode.low) == 0 {
			imageDecode.cond.Wait()
		}
		var task func()
		if n := len(imageDecode.high); n > 0 {
			task = imageDecode.high[n-1]
			imageDecode.high[n-1] = nil
			imageDecode.high = imageDecode.high[:n-1]
			if n == 1 {
				imageDecode.high = nil
			}
		} else {
			task = imageDecode.low[0]
			imageDecode.low[0] = nil
			imageDecode.low = imageDecode.low[1:]
			if len(imageDecode.low) == 0 {
				imageDecode.low = nil
			}
		}
		imageDecode.mu.Unlock()
		task()
	}
}

type thumbDecodeJob struct {
	canceled atomic.Bool
}

type fullDecodeJob struct {
	key      string
	img      transcript.Image
	canceled atomic.Bool
	gen      atomic.Uint64
}

type zoomSource struct {
	id    string
	label string
	img   transcript.Image
	rev   uint64
}

type zoomPendingOpen struct {
	id      string
	label   string
	rev     uint64
	gallery []zoomItem
	idx     int
	drag    *imageDragFile
}

type thumbView struct {
	bm     *ui.Bitmap
	failed bool
}

type artifactThumbEntry struct {
	id         string
	img        transcript.Image
	rev        uint64
	bm         *ui.Bitmap
	bmRev      uint64
	origW      int
	origH      int
	failed     bool
	failedW    int
	failedH    int
	pendingRev uint64
	pendingW   int
	pendingH   int
	targetW    int
	targetH    int
	job        *thumbDecodeJob
	state      *ui.Signal[thumbView]
}

type imageResultKind uint8

const (
	imageResultThumb imageResultKind = iota + 1
	imageResultFull
)

type imageResult struct {
	kind     imageResultKind
	epoch    uint64
	id       string
	rev      uint64
	targetW  int
	targetH  int
	origW    int
	origH    int
	bm       *ui.Bitmap
	failed   bool
	thumbJob *thumbDecodeJob
	fullJob  *fullDecodeJob
}

// artifactThumbTargets is the pixel size a thumbnail must cover at 2x the
// 96x64 box the strip draws, following the text-size scale.
func artifactThumbTargets(k *kit.Kit) (int, int) {
	w := int(2 * k.Px(96))
	h := int(2 * k.Px(64))
	if float32(w) < 2*k.Px(96) {
		w++
	}
	if float32(h) < 2*k.Px(64) {
		h++
	}
	if w < 192 {
		w = 192
	}
	if h < 128 {
		h = 128
	}
	return w, h
}

// thumbMaxSide picks DecodeBitmapScaled's longer-side limit so the scaled
// picture covers at least min(original, target) on both sides, as ui.Cover
// crops a panorama and may need its shorter side at target height.
func thumbMaxSide(w, h, targetW, targetH int) int {
	if w <= 0 || h <= 0 {
		return 1
	}
	long, short := w, h
	targetLong, targetShort := targetW, targetH
	if h > w {
		long, short = h, w
		targetLong, targetShort = targetH, targetW
	}
	if targetLong > long {
		targetLong = long
	}
	if targetShort > short {
		targetShort = short
	}
	maxSide := targetLong
	if need := (targetShort*long + short - 1) / short; need > maxSide {
		maxSide = need
	}
	if maxSide > long {
		maxSide = long
	}
	if maxSide < 1 {
		maxSide = 1
	}
	return maxSide
}

func decodeArtifactThumb(img transcript.Image, targetW, targetH int, job *thumbDecodeJob) (bm *ui.Bitmap, origW, origH int, ok bool) {
	defer func() {
		if recover() != nil {
			bm, origW, origH, ok = nil, 0, 0, false
		}
	}()
	if job.canceled.Load() {
		return nil, 0, 0, false
	}
	raw, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return nil, 0, 0, false
	}
	if job.canceled.Load() {
		return nil, 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || !imagePixelsWithinLimit(cfg.Width, cfg.Height) {
		return nil, 0, 0, false
	}
	w, h := cfg.Width, cfg.Height
	if o := jpegExifOrientation(raw); o >= 5 && o <= 8 {
		w, h = h, w
	}
	maxSide := thumbMaxSide(w, h, targetW, targetH)
	if job.canceled.Load() {
		return nil, 0, 0, false
	}
	decoded, err := scaledBitmapDecoder(raw, maxSide)
	if err != nil || decoded == nil {
		return nil, 0, 0, false
	}
	if job.canceled.Load() {
		return nil, 0, 0, false
	}
	return decoded, w, h, true
}

func decodeFullBitmap(img transcript.Image, job *fullDecodeJob) (bm *ui.Bitmap) {
	defer func() {
		if recover() != nil {
			bm = nil
		}
	}()
	if job.canceled.Load() {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return nil
	}
	if job.canceled.Load() {
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || !imagePixelsWithinLimit(cfg.Width, cfg.Height) {
		return nil
	}
	if job.canceled.Load() {
		return nil
	}
	decoded, err := fullBitmapDecoder(raw)
	if err != nil || decoded == nil {
		return nil
	}
	if job.canceled.Load() {
		return nil
	}
	return decoded
}

// jpegExifOrientation reads the EXIF orientation of a JPEG. Rotated
// orientations 5..8 swap the decoded picture's width and height.
func jpegExifOrientation(jpg []byte) int {
	if len(jpg) < 4 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		return 0
	}
	for i := 2; i+4 <= len(jpg); {
		if jpg[i] != 0xff {
			return 0
		}
		marker, size := jpg[i+1], int(binary.BigEndian.Uint16(jpg[i+2:]))
		if marker == 0xda || size < 2 || i+2+size > len(jpg) {
			return 0
		}
		seg := jpg[i+4 : i+2+size]
		if marker == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffExifOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 0
}

func tiffExifOrientation(t []byte) int {
	if len(t) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	n := int(bo.Uint16(t[ifd:]))
	for e := ifd + 2; e+12 <= len(t) && n > 0; e, n = e+12, n-1 {
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 {
			if o := int(bo.Uint16(t[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 0
		}
	}
	return 0
}

func (v *View) artifactThumb(id string, img transcript.Image, targetW, targetH int) *artifactThumbEntry {
	if v.thumbCache == nil {
		v.thumbCache = map[string]*artifactThumbEntry{}
	}
	entry := v.thumbCache[id]
	if entry != nil && entry.img == img {
		if entry.pendingRev == entry.rev {
			if entry.pendingW >= targetW && entry.pendingH >= targetH {
				return entry
			}
			if entry.job != nil {
				entry.job.canceled.Store(true)
				entry.job = nil
			}
			entry.pendingRev = 0
		}
		if entry.failed {
			return entry
		}
		if entry.bmRev == entry.rev && entry.bm != nil {
			if entry.targetW >= targetW && entry.targetH >= targetH {
				return entry
			}
			if entry.failedW >= targetW && entry.failedH >= targetH {
				return entry
			}
		}
	} else if entry == nil {
		entry = &artifactThumbEntry{
			id:    id,
			img:   img,
			rev:   1,
			state: ui.NewSignal(thumbView{}),
		}
		v.thumbCache[id] = entry
	} else {
		if entry.job != nil {
			entry.job.canceled.Store(true)
			entry.job = nil
		}
		entry.img = img
		entry.rev++
		entry.pendingRev = 0
		entry.pendingW, entry.pendingH = 0, 0
		entry.failed = false
		entry.failedW, entry.failedH = 0, 0
		entry.targetW, entry.targetH = 0, 0
		if p := v.zoomPending; p != nil && p.id == id {
			v.zoomPending = nil
		}
		if entry.bm == nil && entry.state.Peek().failed {
			entry.state.Set(thumbView{})
		}
	}

	job := &thumbDecodeJob{}
	entry.job = job
	entry.pendingRev = entry.rev
	entry.pendingW, entry.pendingH = targetW, targetH
	rev := entry.rev
	epoch := v.imageWorkEpoch()
	enqueueImageDecode(func() {
		bm, origW, origH, ok := decodeArtifactThumb(img, targetW, targetH, job)
		if job.canceled.Load() {
			return
		}
		res := imageResult{
			kind:     imageResultThumb,
			epoch:    epoch,
			id:       id,
			rev:      rev,
			targetW:  targetW,
			targetH:  targetH,
			origW:    origW,
			origH:    origH,
			bm:       bm,
			failed:   !ok,
			thumbJob: job,
		}
		v.deliverImageResult(res)
	}, false)
	return entry
}

func (v *View) imageWorkEpoch() uint64 {
	v.imageMu.Lock()
	defer v.imageMu.Unlock()
	return v.imageEpoch
}

func (v *View) deliverImageResult(res imageResult) {
	v.imageMu.Lock()
	if v.imageEpoch != res.epoch {
		v.imageMu.Unlock()
		return
	}
	v.imageResults = append(v.imageResults, res)
	schedule := !v.imageFlush
	if schedule {
		v.imageFlush = true
	}
	v.imageMu.Unlock()
	if schedule {
		v.postUI(v.flushImageResults)
	}
}

func (v *View) flushImageResults() {
	v.imageMu.Lock()
	results := v.imageResults
	v.imageResults = nil
	v.imageFlush = false
	epoch := v.imageEpoch
	v.imageMu.Unlock()
	for i := range results {
		res := &results[i]
		if res.epoch != epoch {
			continue
		}
		switch res.kind {
		case imageResultThumb:
			v.applyThumbResult(res)
		case imageResultFull:
			v.applyFullResult(res)
		}
	}
}

func (v *View) applyThumbResult(res *imageResult) {
	entry := v.thumbCache[res.id]
	if entry == nil || entry.rev != res.rev || entry.job != res.thumbJob {
		return
	}
	if res.thumbJob.canceled.Load() {
		return
	}
	entry.job = nil
	entry.pendingRev = 0
	entry.pendingW, entry.pendingH = 0, 0
	if res.failed || res.bm == nil {
		if entry.bmRev == entry.rev && entry.bm != nil {
			entry.failedW, entry.failedH = res.targetW, res.targetH
			return
		}
		entry.bm = nil
		entry.bmRev = 0
		entry.origW, entry.origH = 0, 0
		entry.targetW, entry.targetH = 0, 0
		entry.failedW, entry.failedH = 0, 0
		entry.failed = true
		entry.state.Set(thumbView{failed: true})
		if p := v.zoomPending; p != nil && p.id == res.id && p.rev == res.rev {
			v.zoomPending = nil
		}
		return
	}
	entry.bm = res.bm
	entry.bmRev = entry.rev
	entry.origW, entry.origH = res.origW, res.origH
	entry.targetW, entry.targetH = res.targetW, res.targetH
	entry.failed = false
	entry.failedW, entry.failedH = 0, 0
	entry.state.Set(thumbView{bm: res.bm})
	if p := v.zoomPending; p != nil && p.id == res.id && p.rev == res.rev {
		v.zoomPending = nil
		if len(p.gallery) > 1 {
			v.openZoomGallery(p.gallery, p.idx)
		} else {
			v.zoomArtifact(res.id, p.label, entry, p.drag)
		}
	}
	if v.zoomOpenSig != nil && v.zoomOpenSig.Peek() && !v.zoomSettled && v.zoomSrc != nil &&
		v.zoomSrc.id == res.id && v.zoomSrc.rev == res.rev {
		st := v.zoomImgSig.Peek()
		if st.bm == nil {
			w, h := res.origW, res.origH
			if w <= 0 || h <= 0 {
				w, h = res.bm.Size()
			}
			st.bm, st.origW, st.origH = res.bm, w, h
			if st.label == "" {
				st.label = v.zoomSrc.label
			}
			if v.zoomCtl != nil {
				v.zoomCtl.SetContent(float32(w), float32(h))
			}
			v.zoomImgSig.Set(st)
		}
	}
}

func (v *View) applyFullResult(res *imageResult) {
	job := res.fullJob
	if job == nil {
		return
	}
	if v.fullJobs[job.key] == job {
		delete(v.fullJobs, job.key)
	}
	if job.canceled.Load() {
		return
	}
	gen := job.gen.Load()
	if gen == 0 || v.zoomJob != job || v.zoomGen != gen || !v.zoomOpenSig.Peek() {
		return
	}
	v.zoomJob = nil
	job.gen.Store(0)
	v.zoomSettled = true
	v.zoomSrc = nil
	st := v.zoomImgSig.Peek()
	if res.failed || res.bm == nil {
		if st.bm == nil {
			st.failed = true
			v.zoomImgSig.Set(st)
		}
		return
	}
	st.bm = res.bm
	st.failed = false
	if st.origW <= 0 || st.origH <= 0 {
		st.origW, st.origH = res.bm.Size()
	}
	if v.zoomCtl != nil {
		w, h := st.origW, st.origH
		if w <= 0 || h <= 0 {
			w, h = res.bm.Size()
		}
		v.zoomCtl.SetContent(float32(w), float32(h))
	}
	v.zoomImgSig.Set(st)
}

// zoomArtifact opens the enlarged view for an artifact strip picture. It
// waits until the original's upright size is known, so the dialog has its
// final bounds from the first frame, then shows the thumbnail until the
// full picture decodes in the background.
func (v *View) zoomArtifact(id, label string, entry *artifactThumbEntry, drags ...*imageDragFile) {
	if entry == nil {
		return
	}
	var drag *imageDragFile
	if len(drags) > 0 {
		drag = drags[0]
	}
	v.clearZoomGallery()
	if entry.bmRev != entry.rev || entry.bm == nil || entry.origW <= 0 || entry.origH <= 0 {
		v.zoomPending = &zoomPendingOpen{id: id, label: label, rev: entry.rev, drag: drag}
		return
	}
	v.zoomPending = nil
	v.zoomGen++
	gen := v.zoomGen
	src := &zoomSource{id: id, label: label, img: entry.img, rev: entry.rev}
	v.cancelZoomDecode(zoomJobKey(src.id, src.rev))
	v.zoomSrc = src
	v.zoomSettled = false
	v.resetZoomController(entry.origW, entry.origH)
	v.zoomImgSig.Set(zoomState{bm: entry.bm, label: label, origW: entry.origW, origH: entry.origH, drag: drag})
	v.zoomOpenSig.Set(true)
	v.startZoomFull(*src, gen)
}

func zoomJobKey(id string, rev uint64) string {
	return id + "#" + strconv.FormatUint(rev, 10)
}

// zoomArtifacts opens the Lightbox for a Thinking State's artifact strip. A
// single picture keeps the original single-picture zoom; more than one opens
// the multi-picture gallery with the clicked index, decoding the full image
// directly when the picture was folded and never thumbnailed. A folded strip
// (>5) opens at once with a neutral placeholder while a clicked thumbnail is
// still pending; a strip of up to five keeps waiting for its upright size.
func (v *View) zoomArtifacts(artifacts []thinkingArtifact, idx int, entry *artifactThumbEntry) {
	if len(artifacts) == 0 || idx < 0 || idx >= len(artifacts) {
		return
	}
	if len(artifacts) == 1 {
		a := artifacts[0]
		v.zoomArtifact(a.id, artifactLabel(a), entry, &imageDragFile{name: a.name, img: a.img})
		return
	}
	items := make([]zoomItem, len(artifacts))
	for i := range artifacts {
		a := artifacts[i]
		items[i] = zoomItem{id: a.id, label: artifactLabel(a), img: a.img, drag: &imageDragFile{name: a.name, img: a.img}}
	}
	if entry == nil || entry.bmRev != entry.rev || entry.bm == nil || entry.origW <= 0 || entry.origH <= 0 {
		// Folded strips open the gallery at once, with a neutral placeholder
		// until the full picture decodes, even when its thumbnail is still
		// pending. Unfolded strips keep waiting for the upright size.
		if entry != nil && len(artifacts) <= artifactStripDefault {
			v.zoomPending = &zoomPendingOpen{
				id: items[idx].id, label: items[idx].label, rev: entry.rev, gallery: items, idx: idx, drag: items[idx].drag,
			}
			return
		}
	}
	v.openZoomGallery(items, idx)
}

func (v *View) openZoomGallery(items []zoomItem, idx int) {
	if len(items) <= 1 || idx < 0 || idx >= len(items) {
		return
	}
	v.zoomPending = nil
	v.zoomGen++
	gen := v.zoomGen
	v.zoomGallerySig.Set(zoomGallery{items: items, idx: idx})
	v.beginZoomGalleryItem(items[idx], gen)
	v.zoomOpenSig.Set(true)
}

// zoomStep moves the Lightbox gallery by delta, ignoring steps past either
// end so keyboard repeat never leaves the gallery or shows a blank picture.
func (v *View) zoomStep(delta int) {
	if !v.zoomOpenSig.Peek() {
		return
	}
	g := v.zoomGallerySig.Peek()
	if len(g.items) <= 1 {
		return
	}
	next := g.idx + delta
	if next < 0 || next >= len(g.items) || next == g.idx {
		return
	}
	g.idx = next
	v.zoomGallerySig.Set(g)
	v.zoomGen++
	v.beginZoomGalleryItem(g.items[next], v.zoomGen)
}

// zoomEntry returns the cached thumbnail entry and content revision for an
// artifact snapshot, or nil and revision 0 for one not thumbnailed yet.
func (v *View) zoomEntry(id string, img transcript.Image) (*artifactThumbEntry, uint64) {
	if entry := v.thumbCache[id]; entry != nil && entry.img == img {
		return entry, entry.rev
	}
	return nil, 0
}

// beginZoomGalleryItem shows item at once from its cached thumbnail, or a
// neutral placeholder when it has none, and starts its full decode. Switching
// cancels the previous picture's full decode.
func (v *View) beginZoomGalleryItem(item zoomItem, gen uint64) {
	entry, rev := v.zoomEntry(item.id, item.img)
	src := &zoomSource{id: item.id, label: item.label, img: item.img, rev: rev}
	v.cancelZoomDecode(zoomJobKey(src.id, src.rev))
	v.zoomSrc = src
	v.zoomSettled = false
	st := zoomState{label: item.label, drag: item.drag}
	var w, h int
	if entry != nil && entry.bmRev == entry.rev && entry.bm != nil {
		w, h = entry.origW, entry.origH
		if w <= 0 || h <= 0 {
			w, h = entry.bm.Size()
		}
		st.bm, st.origW, st.origH = entry.bm, w, h
	}
	v.resetZoomController(w, h)
	v.zoomImgSig.Set(st)
	v.startZoomFull(*src, gen)
}

func (v *View) clearZoomGallery() {
	if v.zoomGallerySig == nil {
		return
	}
	g := v.zoomGallerySig.Peek()
	if len(g.items) != 0 || g.idx != 0 {
		v.zoomGallerySig.Set(zoomGallery{})
	}
}

// cancelZoomDecode cancels every full decode except the job with keepKey
// and drops it from fullJobs, so a queued decode never starts.
func (v *View) cancelZoomDecode(keepKey string) {
	for key, job := range v.fullJobs {
		if key == keepKey {
			continue
		}
		job.canceled.Store(true)
		job.gen.Store(0)
		delete(v.fullJobs, key)
	}
	if v.zoomJob != nil && v.zoomJob.key != keepKey {
		v.zoomJob.gen.Store(0)
		v.zoomJob = nil
	}
}

func (v *View) startZoomFull(src zoomSource, gen uint64) {
	key := zoomJobKey(src.id, src.rev)
	if v.fullJobs == nil {
		v.fullJobs = map[string]*fullDecodeJob{}
	}
	if job := v.fullJobs[key]; job != nil {
		job.gen.Store(gen)
		v.zoomJob = job
		return
	}
	job := &fullDecodeJob{key: key, img: src.img}
	job.gen.Store(gen)
	v.fullJobs[key] = job
	v.zoomJob = job
	epoch := v.imageWorkEpoch()
	enqueueImageDecode(func() {
		bm := decodeFullBitmap(job.img, job)
		if job.canceled.Load() {
			return
		}
		v.deliverImageResult(imageResult{
			kind:    imageResultFull,
			epoch:   epoch,
			id:      src.id,
			bm:      bm,
			failed:  bm == nil,
			fullJob: job,
		})
	}, true)
}

// resumeZoomDecode restarts the full-resolution decode of an enlargement
// that was still loading when the view unmounted.
func (v *View) resumeZoomDecode() {
	if !v.zoomOpenSig.Peek() || v.zoomSettled || v.zoomSrc == nil {
		return
	}
	v.startZoomFull(*v.zoomSrc, v.zoomGen)
}

// showZoom opens the enlarged view synchronously, for pictures that are
// already decoded; a pending artifact enlargement is left ignored.
func (v *View) showZoom(st zoomState) {
	v.zoomGen++
	v.clearZoomGallery()
	v.cancelZoomDecode("")
	if st.bm != nil && (st.origW <= 0 || st.origH <= 0) {
		st.origW, st.origH = st.bm.Size()
	}
	v.zoomSrc = nil
	v.zoomSettled = true
	v.zoomPending = nil
	v.resetZoomController(st.origW, st.origH)
	v.zoomImgSig.Set(st)
	v.zoomOpenSig.Set(true)
}

// resetZoomController gives the Lightbox a fresh viewer state for a new
// picture, at fit zoom with the picture's original size when known.
func (v *View) resetZoomController(w, h int) {
	ctl := NewZoomController()
	if w > 0 && h > 0 {
		ctl.SetContent(float32(w), float32(h))
	}
	v.zoomCtl = ctl
}

func (v *View) closeZoom() {
	v.zoomGen++
	v.clearZoomGallery()
	v.cancelZoomDecode("")
	v.zoomSrc = nil
	v.zoomSettled = false
	v.zoomPending = nil
	v.zoomCtl = nil
	st := v.zoomImgSig.Peek()
	if st.bm != nil || st.label != "" || st.origW != 0 || st.origH != 0 {
		v.zoomImgSig.Set(zoomState{})
	}
}

// stopImageWork cancels queued and in-flight image work for this view.
// release clears the thumbnail cache and drops the enlarged picture too.
func (v *View) stopImageWork(release bool) {
	v.imageMu.Lock()
	v.imageEpoch++
	v.imageResults = nil
	v.imageFlush = false
	v.imageMu.Unlock()

	for _, entry := range v.thumbCache {
		if entry.job != nil {
			entry.job.canceled.Store(true)
			entry.job = nil
		}
		entry.pendingRev = 0
		entry.pendingW, entry.pendingH = 0, 0
		if release {
			entry.bm = nil
			entry.bmRev = 0
			entry.origW, entry.origH = 0, 0
			entry.targetW, entry.targetH = 0, 0
			entry.failed = false
			entry.failedW, entry.failedH = 0, 0
			if entry.state != nil {
				entry.state.Set(thumbView{})
			}
		}
	}
	if release {
		clear(v.thumbCache)
	}
	for _, job := range v.fullJobs {
		job.canceled.Store(true)
		job.gen.Store(0)
	}
	clear(v.fullJobs)
	v.zoomJob = nil
	v.zoomGen++
	v.zoomPending = nil
	if release {
		v.zoomSrc = nil
		v.zoomSettled = false
		v.zoomCtl = nil
		if v.zoomOpenSig != nil && v.zoomOpenSig.Peek() {
			v.zoomOpenSig.Set(false)
		}
		if v.zoomImgSig != nil {
			v.zoomImgSig.Set(zoomState{})
		}
		v.clearZoomGallery()
	}
}
