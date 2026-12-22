package sessionview

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const (
	imgHeavySessionID    = "image-heavy-0000-4000-8000-000000000001"
	imgHeavyTitle        = "Synthetic image heavy session"
	imgHeavyCwd          = "/tmp/synthetic"
	imgHeavyLatestMarker = "Synthetic latest reply marker"
	imgHeavyWindowW      = 1024
	imgHeavyWindowH      = 640
	imgHeavySamples      = 5
	imgHeavyWaitSettle   = 100 * time.Millisecond
)

var imgHeavyNow = time.Unix(1767225600, 0)

// The full fixture mirrors the diagnostic reference Session's retained window:
// 1,100 messages fetched (400 loaded + 7 pages of 100), 1,022 retained, 135
// images in five Thinking States (14, 18, 38, 51, 14).
var imgHeavyTurnImageCounts = []int{14, 18, 38, 51, 14, 0, 0}
var imgHeavyTurnTools = []int{310, 35, 45, 55, 30, 14, 14}
var imgHeavyQuarterImageCounts = []int{3, 4, 9, 13, 5, 0, 0}

var imgHeavyDims = [135][2]int{
	{340, 203}, {588, 117}, {340, 218}, {340, 240}, {340, 263}, {340, 285}, {340, 308}, {347, 324}, {384, 312},
	{350, 365}, {389, 348}, {348, 411}, {389, 387}, {429, 369}, {386, 430}, {428, 405}, {468, 387}, {422, 447},
	{465, 423}, {412, 495}, {458, 462}, {502, 437}, {447, 508}, {493, 476}, {538, 451}, {481, 520}, {528, 488},
	{574, 462}, {515, 530}, {563, 498}, {499, 578}, {549, 539}, {598, 508}, {532, 585}, {583, 547}, {632, 517},
	{565, 591}, {617, 554}, {544, 642}, {598, 597}, {650, 561}, {576, 647}, {631, 602}, {684, 567}, {609, 649},
	{665, 606}, {583, 704}, {642, 652}, {698, 610}, {616, 704}, {675, 654}, {731, 614}, {649, 703}, {708, 656},
	{764, 618}, {681, 704}, {740, 658}, {652, 759}, {714, 704}, {773, 660}, {684, 757}, {747, 703}, {806, 661},
	{717, 754}, {775, 699}, {677, 804}, {739, 741}, {798, 691}, {703, 791}, {766, 733}, {825, 687}, {732, 783},
	{796, 729}, {696, 844}, {764, 779}, {828, 728}, {730, 838}, {799, 776}, {864, 729}, {766, 835}, {835, 778},
	{901, 732}, {804, 834}, {874, 780}, {769, 901}, {844, 835}, {915, 784}, {810, 900}, {886, 838}, {958, 788},
	{853, 901}, {929, 842}, {816, 976}, {897, 903}, {974, 847}, {861, 975}, {943, 906}, {1021, 852}, {908, 976},
	{990, 911}, {868, 1057}, {955, 978}, {1038, 916}, {916, 1057}, {1004, 981}, {1088, 922}, {965, 1057}, {1054, 985},
	{1139, 928}, {1016, 1058}, {1105, 990}, {972, 1145}, {1067, 1061}, {1157, 995}, {1025, 1142}, {1120, 1063}, {1211, 1000},
	{1078, 1142}, {1174, 1066}, {1105, 1152}, {1132, 1143}, {1228, 1071}, {1160, 1152}, {1186, 1145}, {1283, 1076}, {1217, 1152},
	{1242, 1147}, {2048, 1152}, {2048, 1152}, {2048, 1152}, {2048, 1152}, {2048, 1152}, {2048, 1152}, {2048, 1152}, {2048, 1152},
}

type imgHeavyImage struct {
	w, h int
	data string
}

type imgHeavyMsgSpec struct {
	id      string
	role    string
	content []map[string]any
}

type imgHeavyFixture struct {
	id            string
	all           []protocol.FactoryDroidMessage
	retained      []protocol.FactoryDroidMessage
	scenario      fakedaemon.Scenario
	scenarioJSON  []byte
	images        []imgHeavyImage
	imageCounts   []int
	turnTools     []int
	messageCount  int
	retainedCount int
}

func imgHeavyBlob(seed int, n int) string {
	var b strings.Builder
	b.Grow(n)
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 _-:.\n"
	r := rand.New(rand.NewSource(int64(seed)*7919 + 17))
	for b.Len() < n {
		for i := 0; i < 96 && b.Len() < n; i++ {
			b.WriteByte(chars[r.Intn(len(chars))])
		}
		b.WriteString("synthetic output line\n")
	}
	return b.String()[:n]
}

func imgHeavyJPEG(seed int64, w, h int) (string, error) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(seed))
	pix := img.Pix
	for i := 0; i < len(pix); i += 4 {
		v := byte(rng.Intn(256))
		pix[i] = v
		pix[i+1] = v + byte(rng.Intn(64))
		pix[i+2] = 255 - v/2
		pix[i+3] = 255
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 25}); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func imgHeavyTextBlock(s string) map[string]any {
	return map[string]any{"type": "text", "text": s}
}

func imgHeavyThinkingBlock(s string) map[string]any {
	return map[string]any{"type": "thinking", "thinking": s, "signature": ""}
}

func imgHeavyToolUseBlock(id, name string, input map[string]any) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
}

func imgHeavyToolResultBlock(id string, content any) map[string]any {
	return map[string]any{"type": "tool_result", "toolUseId": id, "content": content}
}

func imgHeavyScriptResult(id string, data string) []any {
	return []any{
		imgHeavyTextBlock("[Script completed · 1 call · log: /tmp/synthetic.log]"),
		imgHeavyTextBlock(`{"toolCallId":"` + id + `","status":"completed"}`),
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/jpeg", "data": data}},
	}
}

func imgHeavyBuildSpecs(prefixLen int, imageCounts, turnTools []int, images []imgHeavyImage) []imgHeavyMsgSpec {
	var specs []imgHeavyMsgSpec
	seq := 0
	nextID := func() string {
		seq++
		return fmt.Sprintf("ih-m-%04d", seq)
	}
	add := func(role string, blocks ...map[string]any) {
		specs = append(specs, imgHeavyMsgSpec{id: nextID(), role: role, content: blocks})
	}
	for i := 0; i < prefixLen/2; i++ {
		id := fmt.Sprintf("ih-prefix-%03d", i)
		add("assistant", imgHeavyToolUseBlock(id, "Read", map[string]any{"file_path": fmt.Sprintf("/tmp/synthetic/prefix%d.go", i)}))
		add("tool", imgHeavyToolResultBlock(id, imgHeavyBlob(i+1000, 512)))
	}
	imgAt := 0
	for turn := range imageCounts {
		add("user", imgHeavyTextBlock(fmt.Sprintf("Synthetic request %d", turn+1)))
		if turn == 0 || turn == 1 {
			add("assistant", imgHeavyThinkingBlock(imgHeavyBlob(turn+2000, 8192)))
		}
		nTools := turnTools[turn]
		for call := 0; call < nTools; call++ {
			id := fmt.Sprintf("ih-c-%d-%03d", turn, call)
			if call < imageCounts[turn] {
				img := images[imgAt]
				imgAt++
				add("assistant",
					imgHeavyThinkingBlock(imgHeavyBlob(turn*100+call+3000, 9000)),
					imgHeavyToolUseBlock(id, "Script", map[string]any{"script": fmt.Sprintf("return %d", call)}),
				)
				add("tool", imgHeavyToolResultBlock(id, imgHeavyScriptResult(id, img.data)))
			} else {
				add("assistant", imgHeavyToolUseBlock(id, "Read", map[string]any{"file_path": fmt.Sprintf("/tmp/synthetic/turn%d/call%d.go", turn+1, call)}))
				add("tool", imgHeavyToolResultBlock(id, imgHeavyBlob(turn*10000+call+5000, 8000)))
			}
		}
		reply := fmt.Sprintf("Synthetic reply %d", turn+1)
		if turn >= len(imageCounts)-2 {
			var lines []string
			if turn == len(imageCounts)-1 {
				lines = append(lines, imgHeavyLatestMarker)
			}
			for line := 0; line < 14; line++ {
				lines = append(lines, fmt.Sprintf("Synthetic summary line %d-%d: %s", turn+1, line+1, imgHeavyBlob(turn*100+line+9000, 60)))
			}
			reply = strings.Join(lines, "\n")
		}
		add("assistant", imgHeavyTextBlock(reply))
	}
	return specs
}

func imgHeavySpecsToProtocol(specs []imgHeavyMsgSpec) ([]protocol.FactoryDroidMessage, error) {
	out := make([]protocol.FactoryDroidMessage, 0, len(specs))
	base := float64(1767225600000)
	parent := ""
	for i, sp := range specs {
		content := make([]protocol.ContentBlock, 0, len(sp.content))
		for _, b := range sp.content {
			raw, err := json.Marshal(b)
			if err != nil {
				return nil, err
			}
			content = append(content, protocol.ContentBlock{Type: b["type"].(string), Raw: raw})
		}
		role := protocol.MessageRole(sp.role)
		out = append(out, protocol.FactoryDroidMessage{
			ID: sp.id, ParentID: parent, Role: role, Visibility: protocol.MessageVisibilityBoth,
			Content: content, CreatedAt: base + float64(i)*1000, UpdatedAt: base + float64(i)*1000,
		})
		parent = sp.id
	}
	return out, nil
}

func imgHeavySpecsToScenario(specs []imgHeavyMsgSpec) fakedaemon.Scenario {
	msgs := make([]fakedaemon.Message, 0, len(specs))
	for _, sp := range specs {
		msgs = append(msgs, fakedaemon.Message{Role: sp.role, Content: sp.content})
	}
	return fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
		Title: imgHeavyTitle, Cwd: imgHeavyCwd, Messages: msgs,
		Extra: map[string]any{"sessionId": imgHeavySessionID, "updatedAt": time.Now().Unix()},
	}}}
}

func imgHeavyRetainedFor(imageCounts, turnTools []int) int {
	n := len(imageCounts) * 2
	for _, k := range turnTools {
		n += 2 * k
	}
	for i := range imageCounts {
		if i == 0 || i == 1 {
			n++
		}
	}
	return n
}

func imgHeavyBuild(prefixLen int, imageCounts, turnTools []int, dims [][2]int) (*imgHeavyFixture, error) {
	totalImages := 0
	for _, n := range imageCounts {
		totalImages += n
	}
	if len(dims) != totalImages {
		return nil, fmt.Errorf("dims %d != images %d", len(dims), totalImages)
	}
	perm := rand.New(rand.NewSource(11)).Perm(totalImages)
	images := make([]imgHeavyImage, totalImages)
	for i, p := range perm {
		d := dims[i]
		data, err := imgHeavyJPEG(int64(100+i*13), d[0], d[1])
		if err != nil {
			return nil, err
		}
		images[p] = imgHeavyImage{w: d[0], h: d[1], data: data}
	}
	specs := imgHeavyBuildSpecs(prefixLen, imageCounts, turnTools, images)
	all, err := imgHeavySpecsToProtocol(specs)
	if err != nil {
		return nil, err
	}
	sc := imgHeavySpecsToScenario(specs)
	scJSON, err := json.Marshal(sc)
	if err != nil {
		return nil, err
	}
	retainedCount := imgHeavyRetainedFor(imageCounts, turnTools)
	start := len(all) - retainedCount
	if start < 0 {
		start = 0
	}
	return &imgHeavyFixture{
		id: imgHeavySessionID, all: all, retained: all[start:], scenario: sc, scenarioJSON: scJSON,
		images: images, imageCounts: imageCounts, turnTools: turnTools,
		messageCount: len(all), retainedCount: len(all) - start,
	}, nil
}

var (
	imgHeavyFullOnce     sync.Once
	imgHeavyFullCache    *imgHeavyFixture
	imgHeavyFullErr      error
	imgHeavyQuarterOnce  sync.Once
	imgHeavyQuarterCache *imgHeavyFixture
	imgHeavyQuarterErr   error
)

func imgHeavyFullFixture(tb testing.TB) *imgHeavyFixture {
	tb.Helper()
	imgHeavyFullOnce.Do(func() {
		dims := make([][2]int, len(imgHeavyDims))
		copy(dims, imgHeavyDims[:])
		imgHeavyFullCache, imgHeavyFullErr = imgHeavyBuild(78, imgHeavyTurnImageCounts, imgHeavyTurnTools, dims)
	})
	if imgHeavyFullErr != nil {
		tb.Fatal(imgHeavyFullErr)
	}
	return imgHeavyFullCache
}

func imgHeavyQuarterFixture(tb testing.TB) *imgHeavyFixture {
	tb.Helper()
	imgHeavyQuarterOnce.Do(func() {
		dims := make([][2]int, 0, 34)
		for i := 0; i < 34; i++ {
			dims = append(dims, imgHeavyDims[(i*4)%len(imgHeavyDims)])
		}
		imgHeavyQuarterCache, imgHeavyQuarterErr = imgHeavyBuild(78, imgHeavyQuarterImageCounts, imgHeavyTurnTools, dims)
	})
	if imgHeavyQuarterErr != nil {
		tb.Fatal(imgHeavyQuarterErr)
	}
	return imgHeavyQuarterCache
}

func imgHeavyStartDaemon(tb testing.TB, fx *imgHeavyFixture) (*fakedaemon.Daemon, string) {
	tb.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		tb.Skip(err)
	}
	dir := tb.TempDir()
	preload := filepath.Join(dir, "preload.mjs")
	if err := os.WriteFile(filepath.Join(dir, "scenario.json"), fx.scenarioJSON, 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(preload, []byte("import fs from 'node:fs'\nprocess.env.DROID_FAKE_SCENARIO = fs.readFileSync(process.env.IMG_HEAVY_SCENARIO_FILE, 'utf8')\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "node"), []byte("#!/bin/sh\nexec '"+node+"' --import '"+preload+"' \"$@\"\n"), 0o755); err != nil {
		tb.Fatal(err)
	}
	tb.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	tb.Setenv("IMG_HEAVY_SCENARIO_FILE", filepath.Join(dir, "scenario.json"))
	d := fakedaemon.Start(tb, fakedaemon.Scenario{})
	return d, d.Sessions[0].SessionID
}

func imgHeavyNewController(tb testing.TB, d *fakedaemon.Daemon) *controller.Controller {
	tb.Helper()
	ctl := controller.New(controller.Config{
		URL:                 d.URL,
		Credential:          func(context.Context) (*droid.Credential, error) { return &droid.Credential{APIKey: "fk-test"}, nil },
		DefaultMessageLimit: LoadedMessageLimit,
	})
	tb.Cleanup(func() { ctl.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := ctl.Connect(ctx); err != nil {
		tb.Fatal(err)
	}
	return ctl
}

func imgHeavyKit() *kit.Kit {
	return kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
}

func imgHeavyNowFixed() time.Time { return imgHeavyNow }

func imgHeavyWaitIdle(baseG int) {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if runtime.NumGoroutine() <= baseG+4 {
			time.Sleep(5 * time.Millisecond)
			var m2 runtime.MemStats
			runtime.ReadMemStats(&m2)
			if m2.TotalAlloc-m.TotalAlloc < 64*1024 {
				return
			}
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// --- bitmap accounting ---

type imgHeavyBitmap struct {
	w, h             int
	basePixels       int64
	levelPixels      int64
	pix              []byte
	avgR, avgG, avgB int
	hasAvg           bool
}

func imgHeavyField(v reflect.Value, name string) reflect.Value {
	if !v.IsValid() {
		return reflect.Value{}
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Value{}
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return reflect.Value{}
	}
	if !v.CanAddr() {
		if !v.CanInterface() {
			return reflect.Value{}
		}
		p := reflect.New(v.Type())
		p.Elem().Set(v)
		v = p.Elem()
	}
	f := v.FieldByName(name)
	if !f.IsValid() {
		return reflect.Value{}
	}
	if !f.CanInterface() && f.CanAddr() {
		f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
	}
	return f
}

func imgHeavyBitmapOf(bm *ui.Bitmap) (imgHeavyBitmap, bool) {
	if bm == nil {
		return imgHeavyBitmap{}, false
	}
	w, h := bm.Size()
	info := imgHeavyBitmap{w: w, h: h, basePixels: int64(w) * int64(h) * 4}
	root := reflect.ValueOf(bm)
	e := root.Elem()
	if imgField := imgHeavyField(e, "img"); imgField.IsValid() && imgField.Kind() == reflect.Pointer && !imgField.IsNil() {
		si := imgField.Elem()
		if pix := imgHeavyField(si, "Pix"); pix.IsValid() && pix.Kind() == reflect.Slice {
			info.pix = pix.Bytes()
		}
	}
	if lv := imgHeavyField(e, "levels"); lv.IsValid() && lv.Kind() == reflect.Slice {
		for i := 0; i < lv.Len(); i++ {
			lvl := lv.Index(i)
			if lvl.Kind() == reflect.Pointer && !lvl.IsNil() {
				si := lvl.Elem()
				lw := int(imgHeavyField(si, "W").Int())
				lh := int(imgHeavyField(si, "H").Int())
				info.levelPixels += int64(lw) * int64(lh) * 4
			}
		}
	}
	if len(info.pix) >= 4 && w > 0 && h > 0 {
		var sr, sg, sb, n int
		for iy := 0; iy < 8; iy++ {
			y := (iy*h + h/2) / 8
			if y >= h {
				y = h - 1
			}
			for ix := 0; ix < 8; ix++ {
				x := (ix*w + w/2) / 8
				if x >= w {
					x = w - 1
				}
				off := (y*w + x) * 4
				if off+3 < len(info.pix) {
					sr += int(info.pix[off])
					sg += int(info.pix[off+1])
					sb += int(info.pix[off+2])
					n++
				}
			}
		}
		if n > 0 {
			info.avgR, info.avgG, info.avgB = sr/n, sg/n, sb/n
			info.hasAvg = true
		}
	}
	return info, true
}

func imgHeavyCollectBitmaps(roots ...any) []imgHeavyBitmap {
	seenPtr := map[uintptr]bool{}
	seenBitmap := map[uintptr]bool{}
	var out []imgHeavyBitmap
	bitmapType := reflect.TypeOf((*ui.Bitmap)(nil))
	viewType := reflect.TypeOf(View{})
	var walk func(v reflect.Value, depth int)
	walk = func(v reflect.Value, depth int) {
		if !v.IsValid() || depth > 128 {
			return
		}
		for v.Kind() == reflect.Interface {
			if v.IsNil() {
				return
			}
			v = v.Elem()
		}
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				return
			}
			if v.Type() == bitmapType {
				ptr := v.Pointer()
				if !seenBitmap[ptr] {
					seenBitmap[ptr] = true
					if info, ok := imgHeavyBitmapOf(v.Interface().(*ui.Bitmap)); ok {
						out = append(out, info)
					}
				}
				return
			}
			ptr := v.Pointer()
			if ptr != 0 {
				if seenPtr[ptr] {
					return
				}
				seenPtr[ptr] = true
			}
			walk(v.Elem(), depth+1)
		case reflect.Struct:
			if !v.CanAddr() {
				if !v.CanInterface() {
					return
				}
				p := reflect.New(v.Type())
				p.Elem().Set(v)
				v = p.Elem()
			}
			for i := 0; i < v.NumField(); i++ {
				name := v.Type().Field(i).Name
				if v.Type() == viewType && name == "env" {
					continue
				}
				if name == "text" || name == "tcache" {
					continue
				}
				f := v.Field(i)
				if !f.CanInterface() && f.CanAddr() {
					f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
				}
				walk(f, depth+1)
			}
		case reflect.Slice, reflect.Array:
			if v.Kind() == reflect.Slice && v.IsNil() {
				return
			}
			et := v.Type().Elem()
			if et.Kind() == reflect.Uint8 || et.Kind() == reflect.String {
				return
			}
			n := v.Len()
			if n > 200000 {
				return
			}
			for i := 0; i < n; i++ {
				e := v.Index(i)
				if e.Kind() == reflect.Struct && !e.CanAddr() {
					if !e.CanInterface() {
						continue
					}
					p := reflect.New(e.Type())
					p.Elem().Set(e)
					e = p.Elem()
				}
				walk(e, depth+1)
			}
		case reflect.Map:
			if v.IsNil() {
				return
			}
			iter := v.MapRange()
			for iter.Next() {
				e := iter.Value()
				if e.Kind() == reflect.Struct && !e.CanAddr() {
					if !e.CanInterface() {
						continue
					}
					p := reflect.New(e.Type())
					p.Elem().Set(e)
					e = p.Elem()
				}
				walk(e, depth+1)
			}
		}
	}
	for _, r := range roots {
		if r != nil {
			walk(reflect.ValueOf(r), 0)
		}
	}
	return out
}

func imgHeavyPixelsOf(bitmaps []imgHeavyBitmap) (total, base, levels int64) {
	for _, b := range bitmaps {
		base += b.basePixels
		levels += b.levelPixels
	}
	return base + levels, base, levels
}

func imgHeavyBoundsNoisy(frame *image.RGBA, r ui.Rect) bool {
	if frame == nil {
		return false
	}
	ar, ag, ab, ok := imgHeavyRegionAvg(frame, r)
	if !ok {
		return false
	}
	// The synthetic photo distribution averages near (127,127,189); a blank
	// placeholder, skeleton or page background is far from it.
	if imgHeavyColorDist(ar, ag, ab, 127, 127, 189) > 55 {
		return false
	}
	return imgHeavyRegionRange(frame, r) >= 5
}

func imgHeavyRegionAvg(frame *image.RGBA, r ui.Rect) (int, int, int, bool) {
	if frame == nil {
		return 0, 0, 0, false
	}
	b := frame.Bounds()
	x0 := int(r.X) + 4
	y0 := int(r.Y) + 4
	x1 := int(r.X+r.W) - 4
	y1 := int(r.Y+r.H) - 4
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if x1-x0 < 4 || y1-y0 < 4 {
		return 0, 0, 0, false
	}
	var sr, sg, sb, n int
	for iy := 0; iy < 6; iy++ {
		y := y0 + (y1-y0-1)*iy/5
		for ix := 0; ix < 6; ix++ {
			x := x0 + (x1-x0-1)*ix/5
			c := frame.RGBAAt(x, y)
			sr += int(c.R)
			sg += int(c.G)
			sb += int(c.B)
			n++
		}
	}
	if n == 0 {
		return 0, 0, 0, false
	}
	return sr / n, sg / n, sb / n, true
}

func imgHeavyRegionRange(frame *image.RGBA, r ui.Rect) int {
	if frame == nil {
		return 0
	}
	b := frame.Bounds()
	x0 := int(r.X) + 4
	y0 := int(r.Y) + 4
	x1 := int(r.X+r.W) - 4
	y1 := int(r.Y+r.H) - 4
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if x1-x0 < 4 || y1-y0 < 4 {
		return 0
	}
	minR, minG, minB := 255, 255, 255
	maxR, maxG, maxB := 0, 0, 0
	for iy := 0; iy < 6; iy++ {
		y := y0 + (y1-y0-1)*iy/5
		for ix := 0; ix < 6; ix++ {
			x := x0 + (x1-x0-1)*ix/5
			c := frame.RGBAAt(x, y)
			if int(c.R) < minR {
				minR = int(c.R)
			}
			if int(c.R) > maxR {
				maxR = int(c.R)
			}
			if int(c.G) < minG {
				minG = int(c.G)
			}
			if int(c.G) > maxG {
				maxG = int(c.G)
			}
			if int(c.B) < minB {
				minB = int(c.B)
			}
			if int(c.B) > maxB {
				maxB = int(c.B)
			}
		}
	}
	d := maxR - minR
	if g := maxG - minG; g > d {
		d = g
	}
	if bl := maxB - minB; bl > d {
		d = bl
	}
	return d
}

func imgHeavyColorDist(r, g, b, tr, tg, tb int) int {
	dr, dg, db := r-tr, g-tg, b-tb
	if dr < 0 {
		dr = -dr
	}
	if dg < 0 {
		dg = -dg
	}
	if db < 0 {
		db = -db
	}
	if dg > dr {
		dr = dg
	}
	if db > dr {
		dr = db
	}
	return dr
}

// --- accessibility row observation ---

type imgHeavyRowObs struct {
	header            string
	rowName           string
	total             int
	shown             int
	hidden            int
	hasHiddenEntry    bool
	hiddenEntryName   string
	hiddenEntryRole   ui.AccessRole
	hiddenEntryBounds ui.Rect
	hiddenEntryFocus  bool
	visiblePics       []ui.Rect
	noisyVisible      int
	extraText         string
}

func imgHeavyParseImageCount(s string) (int, bool) {
	for _, suffix := range []string{" images", " image"} {
		idx := strings.Index(s, suffix)
		if idx < 0 {
			continue
		}
		j := idx
		for j > 0 && s[j-1] >= '0' && s[j-1] <= '9' {
			j--
		}
		if j == idx {
			continue
		}
		if n, err := strconv.Atoi(s[j:idx]); err == nil {
			return n, true
		}
	}
	return 0, false
}

func imgHeavyParseHiddenCount(s string) (int, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] != '+' {
			continue
		}
		j := i + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j > i+1 {
			if n, err := strconv.Atoi(s[i+1 : j]); err == nil {
				return n, true
			}
		}
	}
	lower := strings.ToLower(s)
	idx := strings.Index(lower, " more")
	if idx > 0 {
		j := idx
		for j > 0 && s[j-1] >= '0' && s[j-1] <= '9' {
			j--
		}
		if j < idx {
			if n, err := strconv.Atoi(s[j:idx]); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func imgHeavyHeaderOf(name string) string {
	if idx := strings.Index(name, " Picture from"); idx >= 0 {
		return strings.TrimSpace(name[:idx])
	}
	return strings.TrimSpace(name)
}

func imgHeavyObserveRows(tt *ui.Tester, frame *image.RGBA) []imgHeavyRowObs {
	all := tt.AccessAll()
	var rows []imgHeavyRowObs
	var cur *imgHeavyRowObs
	flush := func() {
		if cur == nil {
			return
		}
		if cur.hidden == 0 {
			if h, ok := imgHeavyParseHiddenCount(cur.rowName); ok {
				cur.hidden = h
				cur.hasHiddenEntry = true
			}
		}
		if cur.hidden == 0 {
			if h, ok := imgHeavyParseHiddenCount(cur.extraText); ok {
				cur.hidden = h
				cur.hasHiddenEntry = true
			}
		}
		if cur.total > 0 || cur.shown > 0 {
			rows = append(rows, *cur)
		}
	}
	for _, a := range all {
		if a.Role == ui.RoleListItem {
			flush()
			cur = &imgHeavyRowObs{rowName: a.Name, extraText: a.Name}
			cur.header = imgHeavyHeaderOf(a.Name)
			if n, ok := imgHeavyParseImageCount(cur.header); ok {
				cur.total = n
			}
			continue
		}
		if cur == nil {
			continue
		}
		if a.Role == ui.RoleDisclosure {
			if n, ok := imgHeavyParseImageCount(a.Name); ok && n > 0 {
				if cur.total == 0 || n > cur.total {
					cur.total = n
					cur.header = a.Name
				}
			}
			continue
		}
		if strings.HasPrefix(a.Name, "Picture from") {
			cur.shown++
			if a.Bounds.W > 0 && a.Bounds.H > 0 {
				cur.visiblePics = append(cur.visiblePics, a.Bounds)
				if imgHeavyBoundsNoisy(frame, a.Bounds) {
					cur.noisyVisible++
				}
			}
			continue
		}
		if a.Role == ui.RoleButton || a.Role == ui.RoleLink || a.Role == ui.RoleDisclosure || a.Role == ui.RolePopUpButton {
			if a.Name != "" && a.Name != "Copy reply" {
				cur.extraText += " | " + a.Name
				if h, ok := imgHeavyParseHiddenCount(a.Name); ok {
					cur.hidden = h
					cur.hasHiddenEntry = true
					cur.hiddenEntryName = a.Name
					cur.hiddenEntryRole = a.Role
					cur.hiddenEntryBounds = a.Bounds
					cur.hiddenEntryFocus = a.Focusable
				}
			}
		}
	}
	flush()
	return rows
}

type imgHeavyRowSummary struct {
	header string
	total  int
	shown  int
	hidden int
}

func imgHeavySummaries(rows []imgHeavyRowObs) []imgHeavyRowSummary {
	out := make([]imgHeavyRowSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, imgHeavyRowSummary{header: r.header, total: r.total, shown: r.shown, hidden: r.hidden})
	}
	return out
}

// --- measurement ---

type imgHeavySample struct {
	MaxFrameMs      float64
	ThumbRGBAMb     float64
	LoadMs          float64
	LoadAllocMb     float64
	OpenBlockMs     float64
	FirstContentMs  float64
	PicturesReadyMs float64
}

type imgHeavyScrollResult struct {
	rows            []imgHeavyRowSummary
	thumbTotalBytes int64
	thumbBaseBytes  int64
	thumbLevelBytes int64
	picturesReadyMs float64
	maxFrameMs      float64
}

type imgHeavyTrack struct {
	header       string
	total        int
	firstSeen    time.Time
	lastProgress time.Time
	lastSeen     time.Time
	sig          string
	frames       int
	ready        bool
	readyAt      time.Duration
	lastObs      imgHeavyRowObs
	firstIndex   int
}

func imgHeavyEvalRows(tt *ui.Tester, frame *image.RGBA, tracks map[string]*imgHeavyTrack, order *[]string, frameStart, frameEnd time.Time) {
	rows := imgHeavyObserveRows(tt, frame)
	for _, r := range rows {
		header := r.header
		if header == "" {
			header = fmt.Sprintf("images-%d", r.total)
		}
		tr := tracks[header]
		if tr == nil {
			tr = &imgHeavyTrack{header: header, total: r.total, firstSeen: frameStart, lastProgress: frameStart, firstIndex: len(*order)}
			tracks[header] = tr
			*order = append(*order, header)
		}
		if r.total > tr.total {
			tr.total = r.total
		}
		sig := fmt.Sprintf("%d/%d/%d/%d/%s", r.shown, r.total, len(r.visiblePics), r.noisyVisible, r.extraText)
		if sig != tr.sig {
			tr.sig = sig
			tr.lastProgress = frameEnd
		}
		tr.lastObs = r
		tr.lastSeen = frameEnd
		tr.frames++
		if !tr.ready && len(r.visiblePics) > 0 && r.noisyVisible == len(r.visiblePics) && tr.frames >= 2 && frameEnd.Sub(tr.lastProgress) >= imgHeavyWaitSettle {
			tr.ready = true
			tr.readyAt = tr.lastProgress.Sub(tr.firstSeen)
		}
	}
}

func imgHeavyWaitReady(tracks map[string]*imgHeavyTrack) bool {
	for _, tr := range tracks {
		if tr.ready {
			continue
		}
		if len(tr.lastObs.visiblePics) > 0 {
			return false
		}
	}
	return true
}

func imgHeavyAllReady(tracks map[string]*imgHeavyTrack) bool {
	if len(tracks) == 0 {
		return false
	}
	for _, tr := range tracks {
		if !tr.ready {
			return false
		}
	}
	return true
}

func imgHeavyMeasureLoadScroll(tb testing.TB, fx *imgHeavyFixture, k *kit.Kit) (imgHeavySample, imgHeavyScrollResult) {
	tb.Helper()
	var sample imgHeavySample
	var scroll imgHeavyScrollResult

	ctl := controller.New(controller.Config{})
	store := ctl.Store()
	store.LoadSession(fx.id, fx.retained, session.LoadOptions{WorkingState: protocol.DroidWorkingStateIdle})

	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	start := time.Now()
	v := New(fx.id, Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	})
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, imgHeavyWindowW, imgHeavyWindowH, ui.TesterOptions{Now: imgHeavyNowFixed()})

	loadDeadline := time.Now().Add(15 * time.Second)
	for !tt.HasText(imgHeavyLatestMarker) {
		if time.Now().After(loadDeadline) {
			tb.Fatalf("load: latest marker not visible; texts=%q", tt.Texts())
		}
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	loadEnd := time.Now()
	runtime.ReadMemStats(&m1)
	sample.LoadMs = float64(loadEnd.Sub(start)) / float64(time.Millisecond)
	sample.LoadAllocMb = float64(m1.TotalAlloc-m0.TotalAlloc) / 1e6

	center := ui.Point{X: 450, Y: 300}
	tracks := map[string]*imgHeavyTrack{}
	var order []string
	maxFrameMs := 0.0
	updateFrame := func(d time.Duration) {
		ms := float64(d) / float64(time.Millisecond)
		if ms > maxFrameMs {
			maxFrameMs = ms
		}
	}
	// Account for any picture row already mounted at load.
	imgHeavyEvalRows(tt, tt.Image(), tracks, &order, start, loadEnd)

	const maxSteps = 40
	for step := 0; step < maxSteps; step++ {
		if len(tracks) >= len(fx.imageCounts) && imgHeavyAllReady(tracks) {
			break
		}
		t0 := time.Now()
		tt.Scroll(center, 0, -400)
		updateFrame(time.Since(t0))
		tEnd := time.Now()
		imgHeavyEvalRows(tt, tt.Image(), tracks, &order, t0, tEnd)
		waitDeadline := time.Now().Add(8 * time.Second)
		for !imgHeavyWaitReady(tracks) {
			if time.Now().After(waitDeadline) {
				frame := tt.Image()
				var detail []string
				for _, r := range imgHeavyObservedRows(tracks, order) {
					for i, b := range r.visiblePics {
						ar, ag, ab, ok := imgHeavyRegionAvg(frame, b)
						detail = append(detail, fmt.Sprintf("%d:%dx%d@%d,%d ok=%v avg=%d,%d,%d range=%d", i, int(b.W), int(b.H), int(b.X), int(b.Y), ok, ar, ag, ab, imgHeavyRegionRange(frame, b)))
					}
				}
				tb.Fatalf("scroll step %d: pictures not ready: %+v detail=%v", step, imgHeavyObservedRows(tracks, order), detail)
			}
			time.Sleep(5 * time.Millisecond)
			f0 := time.Now()
			tt.Frame()
			updateFrame(time.Since(f0))
			fEnd := time.Now()
			imgHeavyEvalRows(tt, tt.Image(), tracks, &order, f0, fEnd)
		}
	}
	if len(tracks) < 5 || !imgHeavyAllReady(tracks) {
		tb.Fatalf("scroll: saw %d image rows, all ready=%v: %+v", len(tracks), imgHeavyAllReady(tracks), imgHeavySummaries(imgHeavyObservedRows(tracks, order)))
	}

	bitmaps := imgHeavyCollectBitmaps(v, tt)
	totalBytes, baseBytes, levelBytes := imgHeavyPixelsOf(bitmaps)
	readyMax := time.Duration(0)
	for _, tr := range tracks {
		if tr.readyAt > readyMax {
			readyMax = tr.readyAt
		}
	}
	scroll.rows = imgHeavySummaries(imgHeavyObservedRows(tracks, order))
	scroll.thumbTotalBytes, scroll.thumbBaseBytes, scroll.thumbLevelBytes = totalBytes, baseBytes, levelBytes
	scroll.picturesReadyMs = float64(readyMax) / float64(time.Millisecond)
	scroll.maxFrameMs = maxFrameMs

	sample.MaxFrameMs = maxFrameMs
	sample.ThumbRGBAMb = float64(totalBytes) / 1e6
	sample.PicturesReadyMs = scroll.picturesReadyMs

	tt.Close()
	v.Release()
	ctl.Close()
	return sample, scroll
}

func imgHeavyObservedRows(tracks map[string]*imgHeavyTrack, order []string) []imgHeavyRowObs {
	out := make([]imgHeavyRowObs, 0, len(order))
	for _, h := range order {
		if tr := tracks[h]; tr != nil {
			out = append(out, tr.lastObs)
		}
	}
	return out
}

func imgHeavyMeasureOpen(tb testing.TB, d *fakedaemon.Daemon, sid string, retained int, k *kit.Kit) (firstContentMs, openBlockMs float64) {
	tb.Helper()
	ctl := imgHeavyNewController(tb, d)
	defer ctl.Close()
	v := New(sid, Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	})
	start := time.Now()
	v.Open()
	t0 := time.Now()
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, imgHeavyWindowW, imgHeavyWindowH, ui.TesterOptions{Now: imgHeavyNowFixed()})
	openBlock := time.Since(t0)
	if tt.HasText(imgHeavyLatestMarker) {
		firstContentMs = float64(time.Since(start)) / float64(time.Millisecond)
	}
	settleCount := 0
	deadline := time.Now().Add(20 * time.Second)
	for {
		marker := tt.HasText(imgHeavyLatestMarker)
		sess := ctl.Store().Session(sid)
		count := 0
		if sess != nil {
			count = sess.MessageCount()
		}
		if marker && firstContentMs == 0 {
			firstContentMs = float64(time.Since(start)) / float64(time.Millisecond)
		}
		settled := marker && count == retained && !v.Busy()
		if settled {
			settleCount++
			if settleCount >= 3 {
				break
			}
		} else {
			settleCount = 0
		}
		if time.Now().After(deadline) {
			tb.Fatalf("open: did not settle: marker=%v count=%d/%d busy=%v texts=%q", marker, count, retained, v.Busy(), tt.Texts())
		}
		time.Sleep(time.Millisecond)
		f0 := time.Now()
		tt.Frame()
		if d := time.Since(f0); d > openBlock {
			openBlock = d
		}
	}
	tt.Close()
	v.Release()
	ctl.Close()
	return firstContentMs, float64(openBlock) / float64(time.Millisecond)
}

// --- correctness check fixture ---

type imgHeavyCheckFixture struct {
	id     string
	msgs   []protocol.FactoryDroidMessage
	colors []color.RGBA
	dims   [][2]int
	raw    [][]byte
	avg    [][3]int
}

func imgHeavyPatternJPEG(seed int64, w, h int, base color.RGBA) ([]byte, string) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(seed))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := int(base.R) + (x*100)/max(w, 1) - 50 + rng.Intn(60) - 30
			g := int(base.G) + (y*100)/max(h, 1) - 50 + rng.Intn(60) - 30
			b := int(base.B) + ((x+y)*60)/max(w+h, 1) - 30 + rng.Intn(60) - 30
			clamp := func(v int) uint8 {
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(v)
			}
			off := (y*w + x) * 4
			img.Pix[off] = clamp(r)
			img.Pix[off+1] = clamp(g)
			img.Pix[off+2] = clamp(b)
			img.Pix[off+3] = 255
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
		panic(err)
	}
	return buf.Bytes(), base64.StdEncoding.EncodeToString(buf.Bytes())
}

func imgHeavyDecodedAvg(raw []byte) (int, int, int) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return 0, 0, 0
	}
	b := img.Bounds()
	var sr, sg, sb, n int
	for iy := 0; iy < 8; iy++ {
		y := b.Min.Y + (iy*(b.Dy()-1))/7
		for ix := 0; ix < 8; ix++ {
			x := b.Min.X + (ix*(b.Dx()-1))/7
			r, g, bl, _ := img.At(x, y).RGBA()
			sr += int(r >> 8)
			sg += int(g >> 8)
			sb += int(bl >> 8)
			n++
		}
	}
	if n == 0 {
		return 0, 0, 0
	}
	return sr / n, sg / n, sb / n
}

func imgHeavyCheckBlock(m map[string]any) protocol.ContentBlock {
	raw, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return protocol.ContentBlock{Type: m["type"].(string), Raw: raw}
}

func imgHeavyBuildCheck(prefix string, colors []color.RGBA, dims [][2]int) *imgHeavyCheckFixture {
	fx := &imgHeavyCheckFixture{id: "image-check-0000-4000-8000-000000000001", colors: colors, dims: dims}
	base := float64(1767225600000)
	ts := base
	var msgs []protocol.FactoryDroidMessage
	parent := ""
	add := func(id, role string, blocks ...protocol.ContentBlock) {
		msgs = append(msgs, protocol.FactoryDroidMessage{
			ID: id, ParentID: parent, Role: protocol.MessageRole(role), Visibility: protocol.MessageVisibilityBoth,
			Content: blocks, CreatedAt: ts, UpdatedAt: ts,
		})
		parent = id
		ts += 1000
	}
	userID := prefix + "-u"
	add(userID, "user", imgHeavyCheckBlock(imgHeavyTextBlock("Synthetic check request")))
	for i := range colors {
		raw, b64 := imgHeavyPatternJPEG(int64(500+i*17), dims[i][0], dims[i][1], colors[i])
		fx.raw = append(fx.raw, raw)
		ar, ag, ab := imgHeavyDecodedAvg(raw)
		fx.avg = append(fx.avg, [3]int{ar, ag, ab})
		callID := fmt.Sprintf("%s-call-%d", prefix, i)
		add(fmt.Sprintf("%s-a-%d", prefix, i), "assistant",
			imgHeavyCheckBlock(imgHeavyToolUseBlock(callID, "Script", map[string]any{"script": fmt.Sprintf("return %d", i)})))
		result := []any{
			imgHeavyTextBlock("[Script completed · 1 call · log: /tmp/synthetic.log]"),
			imgHeavyTextBlock(`{"toolCallId":"` + callID + `","status":"completed"}`),
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "mediaType": "image/jpeg", "data": b64}},
		}
		add(fmt.Sprintf("%s-t-%d", prefix, i), "tool", imgHeavyCheckBlock(imgHeavyToolResultBlock(callID, result)))
	}
	add(prefix+"-r", "assistant", imgHeavyCheckBlock(imgHeavyTextBlock("Synthetic check reply")))
	fx.msgs = msgs
	return fx
}

func imgHeavyCheckReplaceImage(fx *imgHeavyCheckFixture, msgIndex int, b64 string) protocol.FactoryDroidMessage {
	orig := fx.msgs[msgIndex]
	blocks := make([]protocol.ContentBlock, len(orig.Content))
	copy(blocks, orig.Content)
	var resBlock map[string]any
	if err := json.Unmarshal(orig.Content[0].Raw, &resBlock); err != nil {
		panic(err)
	}
	content, _ := resBlock["content"].([]any)
	callID, _ := resBlock["toolUseId"].(string)
	if len(content) >= 3 {
		if imgMap, ok := content[len(content)-1].(map[string]any); ok {
			src, _ := imgMap["source"].(map[string]any)
			if src == nil {
				src = map[string]any{"type": "base64", "mediaType": "image/jpeg"}
				imgMap["source"] = src
			}
			src["data"] = b64
			resBlock["content"] = content
		}
	}
	_ = callID
	blocks[0] = imgHeavyCheckBlock(resBlock)
	updated := orig
	updated.Content = blocks
	return updated
}

func imgHeavyNotifyStore(tb testing.TB, store *session.Store, sessionID string, payload any) {
	tb.Helper()
	n, err := protocol.NewSessionNotificationParamsNotification(payload)
	if err != nil {
		tb.Fatal(err)
	}
	if err := store.HandleNotification(protocol.SessionNotificationParams{
		SessionID:    sessionID,
		Notification: n,
	}, session.HandleOptions{}); err != nil {
		tb.Fatal(err)
	}
}

func imgHeavyStartCheck(tb testing.TB, fx *imgHeavyCheckFixture, k *kit.Kit) (*controller.Controller, *View, *ui.Tester) {
	tb.Helper()
	ctl := controller.New(controller.Config{})
	store := ctl.Store()
	store.LoadSession(fx.id, fx.msgs, session.LoadOptions{WorkingState: protocol.DroidWorkingStateIdle})
	v := New(fx.id, Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	})
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, imgHeavyWindowW, imgHeavyWindowH, ui.TesterOptions{Now: imgHeavyNowFixed()})
	return ctl, v, tt
}

func imgHeavyWaitUntil(tb testing.TB, tt *ui.Tester, what string, timeout time.Duration, cond func() bool) {
	tb.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			tb.Fatalf("%s: timed out; texts=%q", what, tt.Texts())
		}
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
}

func imgHeavyCheckRow(tb testing.TB, tt *ui.Tester, wantTotal int) imgHeavyRowObs {
	tb.Helper()
	var found imgHeavyRowObs
	ok := false
	imgHeavyWaitUntil(tb, tt, "check row", 3*time.Second, func() bool {
		rows := imgHeavyObserveRows(tt, tt.Image())
		for _, r := range rows {
			if r.total == wantTotal {
				found = r
				ok = true
				return true
			}
		}
		return false
	})
	if !ok {
		tb.Fatalf("check row %d images not found", wantTotal)
	}
	return found
}

func imgHeavyVisiblePicButtons(tt *ui.Tester) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, a := range tt.AccessAll() {
		if strings.HasPrefix(a.Name, "Picture from") && a.Bounds.W > 0 && a.Bounds.H > 0 {
			out = append(out, a)
		}
	}
	return out
}

func imgHeavyCountPicButtons(tt *ui.Tester) int {
	n := 0
	for _, a := range tt.AccessAll() {
		if strings.HasPrefix(a.Name, "Picture from") {
			n++
		}
	}
	return n
}

// --- checks ---

func imgHeavyRunChecks(tb *testing.T, fullFx *imgHeavyFixture, k *kit.Kit) {
	tb.Helper()

	// 1-3: image count/order, optional cap "+X", zoom full resolution, 2x thumbnail size.
	tb.Run("images_order_cap_zoom_scale", func(tb *testing.T) {
		colors := []color.RGBA{
			{R: 220, G: 50, B: 50, A: 255},
			{R: 40, G: 180, B: 70, A: 255},
			{R: 50, G: 80, B: 220, A: 255},
			{R: 230, G: 185, B: 40, A: 255},
		}
		dims := [][2]int{{400, 300}, {640, 360}, {300, 500}, {150, 100}}
		fx := imgHeavyBuildCheck("chk", colors, dims)
		ctl, v, tt := imgHeavyStartCheck(tb, fx, k)
		defer func() {
			tt.Close()
			v.Release()
			ctl.Close()
		}()
		imgHeavyWaitUntil(tb, tt, "check transcript", 5*time.Second, func() bool {
			return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) > 0
		})
		row := imgHeavyCheckRow(tb, tt, len(colors))
		if row.total != len(colors) {
			tb.Fatalf("row total = %d, want %d", row.total, len(colors))
		}
		if row.shown <= 0 || row.shown > len(colors) {
			tb.Fatalf("row shown = %d, want 1..%d", row.shown, len(colors))
		}
		// Wait for the displayed thumbnails to show the expected colors in order.
		shownColors := func() (bool, string) {
			buttons := imgHeavyVisiblePicButtons(tt)
			if len(buttons) < row.shown {
				return false, fmt.Sprintf("visible buttons %d < shown %d", len(buttons), row.shown)
			}
			frame := tt.Image()
			for i := 0; i < row.shown; i++ {
				r, g, b, ok := imgHeavyRegionAvg(frame, buttons[i].Bounds)
				if !ok {
					return false, fmt.Sprintf("button %d has no area", i)
				}
				er, eg, eb := fx.avg[i][0], fx.avg[i][1], fx.avg[i][2]
				if imgHeavyColorDist(r, g, b, er, eg, eb) > 55 {
					return false, fmt.Sprintf("button %d avg (%d,%d,%d), want (%d,%d,%d)", i, r, g, b, er, eg, eb)
				}
			}
			return true, ""
		}
		var lastWhy string
		imgHeavyWaitUntil(tb, tt, "check thumbnails shown", 3*time.Second, func() bool {
			ok, why := shownColors()
			lastWhy = why
			return ok
		})
		_ = lastWhy
		if row.shown < row.total {
			// A capped row must expose "+X" with shown + X = total and an entry to see hidden images.
			if row.hidden == 0 || row.shown+row.hidden != row.total {
				tb.Fatalf("capped row: shown=%d hidden=%d total=%d, want shown+X=total", row.shown, row.hidden, row.total)
			}
			if !row.hasHiddenEntry || row.hiddenEntryName == "" {
				tb.Fatalf("capped row: no +%d entry found", row.hidden)
			}
			clicked := false
			if row.hiddenEntryBounds.W > 0 && row.hiddenEntryBounds.H > 0 {
				tt.ClickAt(ui.Point{X: row.hiddenEntryBounds.X + row.hiddenEntryBounds.W/2, Y: row.hiddenEntryBounds.Y + row.hiddenEntryBounds.H/2})
				clicked = true
			} else if err := tt.Click(row.hiddenEntryName); err == nil {
				clicked = true
			}
			if !clicked {
				tb.Fatalf("capped row: +%d entry %q is not reachable", row.hidden, row.hiddenEntryName)
			}
			tt.Frame()
			imgHeavyWaitUntil(tb, tt, "hidden images entry", 3*time.Second, func() bool {
				return imgHeavyCountPicButtons(tt) >= row.total
			})
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
		}
		// Zoom: clicking a thumbnail shows the full-resolution original.
		buttons := imgHeavyVisiblePicButtons(tt)
		if len(buttons) == 0 {
			tb.Fatal("no visible picture button to click")
		}
		b := buttons[0].Bounds
		tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		tt.Frame()
		imgHeavyWaitUntil(tb, tt, "zoom opens", 3*time.Second, func() bool { return v.Zoomed() })
		if _, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image"); !ok {
			tb.Fatalf("zoom dialog not found: %v", tt.AccessAll())
		}
		var zoomFound bool
		imgHeavyWaitUntil(tb, tt, "zoom full-res bitmap", 3*time.Second, func() bool {
			for _, bm := range imgHeavyCollectBitmaps(v, tt) {
				if bm.w == dims[0][0] && bm.h == dims[0][1] && len(bm.pix) >= 4 {
					zoomFound = true
					return true
				}
			}
			return false
		})
		if !zoomFound {
			tb.Fatalf("zoom did not produce a bitmap of original size %dx%d", dims[0][0], dims[0][1])
		}
		// Compare zoom bitmap pixels against the decoded original.
		origImg, _, err := image.Decode(bytes.NewReader(fx.raw[0]))
		if err != nil {
			tb.Fatal(err)
		}
		var matched bool
		for _, bm := range imgHeavyCollectBitmaps(v, tt) {
			if bm.w != dims[0][0] || bm.h != dims[0][1] || len(bm.pix) < 4 {
				continue
			}
			var maxDiff int
			ok := true
			for iy := 0; iy < 5 && ok; iy++ {
				y := (iy * (dims[0][1] - 1)) / 4
				for ix := 0; ix < 5; ix++ {
					x := (ix * (dims[0][0] - 1)) / 4
					off := (y*dims[0][0] + x) * 4
					if off+3 >= len(bm.pix) {
						ok = false
						break
					}
					r, g, bl, _ := origImg.At(x, y).RGBA()
					d := imgHeavyColorDist(int(bm.pix[off]), int(bm.pix[off+1]), int(bm.pix[off+2]), int(r>>8), int(g>>8), int(bl>>8))
					if d > maxDiff {
						maxDiff = d
					}
				}
			}
			if ok && maxDiff <= 16 {
				matched = true
				break
			}
		}
		if !matched {
			tb.Fatal("zoom bitmap pixels do not match the original full-resolution image")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()

		// Thumbnail scale at 2x: covering 96x64 needs at least 192x128 px unless the original edge is smaller.
		bitmaps := imgHeavyCollectBitmaps(v, tt)
		for i, origDim := range dims {
			er, eg, eb := fx.avg[i][0], fx.avg[i][1], fx.avg[i][2]
			matchedAny := false
			for _, bm := range bitmaps {
				if !bm.hasAvg || imgHeavyColorDist(bm.avgR, bm.avgG, bm.avgB, er, eg, eb) > 60 {
					continue
				}
				matchedAny = true
				minW := origDim[0]
				if minW > 192 {
					minW = 192
				}
				minH := origDim[1]
				if minH > 128 {
					minH = 128
				}
				if bm.w < minW || bm.h < minH {
					tb.Fatalf("thumbnail %d is %dx%d, needs at least %dx%d for 96x64 at 2x (original %dx%d)", i, bm.w, bm.h, minW, minH, origDim[0], origDim[1])
				}
				if bm.w > origDim[0] || bm.h > origDim[1] {
					tb.Fatalf("thumbnail %d is %dx%d, larger than original %dx%d", i, bm.w, bm.h, origDim[0], origDim[1])
				}
			}
			if !matchedAny {
				tb.Fatalf("no thumbnail bitmap found for image %d", i)
			}
		}
	})

	// 4: image content changed updates cache; bad image does not crash or leave a blank placeholder.
	tb.Run("content_update_and_bad_image", func(tb *testing.T) {
		colors := []color.RGBA{
			{R: 220, G: 50, B: 50, A: 255},
			{R: 40, G: 180, B: 70, A: 255},
			{R: 50, G: 80, B: 220, A: 255},
		}
		dims := [][2]int{{400, 300}, {640, 360}, {300, 500}}
		fx := imgHeavyBuildCheck("upd", colors, dims)
		ctl, v, tt := imgHeavyStartCheck(tb, fx, k)
		defer func() {
			tt.Close()
			v.Release()
			ctl.Close()
		}()
		imgHeavyWaitUntil(tb, tt, "update transcript", 5*time.Second, func() bool {
			return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) > 0
		})
		row := imgHeavyCheckRow(tb, tt, len(colors))
		if row.shown < 2 {
			tb.Fatalf("update fixture shows %d pictures", row.shown)
		}
		// Change image 0 to a distinct cyan pattern.
		newColor := color.RGBA{R: 40, G: 210, B: 220, A: 255}
		raw, b64 := imgHeavyPatternJPEG(9001, dims[0][0], dims[0][1], newColor)
		nr, ng, nb := imgHeavyDecodedAvg(raw)
		updated := imgHeavyCheckReplaceImage(fx, 2, b64) // messages: user, a0, t0 -> index 2
		imgHeavyNotifyStore(tb, ctl.Store(), fx.id, protocol.CreateMessageNotification{Type: "create_message", Message: updated})
		var changed bool
		imgHeavyWaitUntil(tb, tt, "changed image", 3*time.Second, func() bool {
			buttons := imgHeavyVisiblePicButtons(tt)
			if len(buttons) == 0 {
				return false
			}
			r, g, b, ok := imgHeavyRegionAvg(tt.Image(), buttons[0].Bounds)
			if !ok {
				return false
			}
			if imgHeavyColorDist(r, g, b, nr, ng, nb) <= 55 {
				changed = true
				return true
			}
			return false
		})
		if !changed {
			tb.Fatal("changed image content did not update the cache")
		}
		// Replace image 1 with invalid image data.
		bad := imgHeavyCheckReplaceImage(fx, 4, base64.StdEncoding.EncodeToString([]byte("not an image")))
		imgHeavyNotifyStore(tb, ctl.Store(), fx.id, protocol.CreateMessageNotification{Type: "create_message", Message: bad})
		for i := 0; i < 5; i++ {
			tt.Frame()
		}
		// No blank placeholder: every visible picture button either matches a good color or has real content.
		frame := tt.Image()
		goodAvg := [][3]int{fx.avg[0], fx.avg[1], fx.avg[2], {nr, ng, nb}}
		buttons := imgHeavyVisiblePicButtons(tt)
		if len(buttons) == 0 {
			tb.Fatal("after bad image no pictures remain")
		}
		for i, b := range buttons {
			r, g, bl, ok := imgHeavyRegionAvg(frame, b.Bounds)
			if !ok {
				tb.Fatalf("bad-image button %d has no area", i)
			}
			good := false
			for _, c := range goodAvg {
				if imgHeavyColorDist(r, g, bl, c[0], c[1], c[2]) <= 60 {
					good = true
					break
				}
			}
			if !good && imgHeavyRegionRange(frame, b.Bounds) < 20 {
				tb.Fatalf("bad image left a blank placeholder (button %d avg %d,%d,%d)", i, r, g, bl)
			}
		}
	})

	// 5: after Release, background decode writes nothing to the View and memory is freed.
	tb.Run("release_stops_background_and_frees", func(tb *testing.T) {
		ctl := controller.New(controller.Config{})
		store := ctl.Store()
		store.LoadSession(fullFx.id, fullFx.retained, session.LoadOptions{WorkingState: protocol.DroidWorkingStateIdle})
		v := New(fullFx.id, Env{
			Controller: ctl,
			Ctx:        context.Background(),
			Kit:        func() *kit.Kit { return k },
		})
		tt := ui.NewTesterWith(func() {
			k.BindTheme()
			v.Build(nil)
		}, imgHeavyWindowW, imgHeavyWindowH, ui.TesterOptions{Now: imgHeavyNowFixed()})
		center := ui.Point{X: 450, Y: 300}
		mounted := false
		for step := 0; step < 8 && !mounted; step++ {
			tt.Scroll(center, 0, -400)
			if imgHeavyCountPicButtons(tt) > 0 {
				mounted = true
			}
		}
		if !mounted {
			tb.Fatal("release check did not mount a picture row")
		}
		runtime.GC()
		var before runtime.MemStats
		runtime.ReadMemStats(&before)
		beforeHeap := before.HeapAlloc
		_, basePixels, levelPixels := imgHeavyPixelsOf(imgHeavyCollectBitmaps(v))
		releasedPixels := basePixels + levelPixels

		v.Release()
		for i := 0; i < 20; i++ {
			time.Sleep(5 * time.Millisecond)
			tt.Frame()
		}
		if n := imgHeavyCountPicButtons(tt); n != 0 {
			tb.Fatalf("after Release %d picture buttons remain", n)
		}
		if n := len(v.Entries()); n != 0 {
			tb.Fatalf("after Release %d entries remain", n)
		}
		if bms := imgHeavyCollectBitmaps(v); len(bms) != 0 {
			tb.Fatalf("after Release %d bitmaps remain reachable from View", len(bms))
		}
		tt.Close()
		runtime.GC()
		var after runtime.MemStats
		runtime.ReadMemStats(&after)
		if after.HeapAlloc > beforeHeap {
			tb.Fatalf("after Release heap grew: %d -> %d", beforeHeap, after.HeapAlloc)
		}
		if releasedPixels >= 4_000_000 {
			drop := beforeHeap - after.HeapAlloc
			if drop < uint64(releasedPixels/2) {
				tb.Fatalf("after Release heap dropped %d bytes, want at least half of %d retained pixel bytes", drop, releasedPixels)
			}
		}
		ctl.Close()
	})
}

// --- benchmark entry ---

func imgHeavyMedianNoise(values []float64) (median, noise float64) {
	if len(values) == 0 {
		return 0, 0
	}
	sorted := append([]float64(nil), values...)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j] < sorted[i] {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	n := len(sorted)
	if n%2 == 1 {
		median = sorted[n/2]
	} else {
		median = (sorted[n/2-1] + sorted[n/2]) / 2
	}
	noise = (sorted[n-1] - sorted[0]) / 2
	return median, noise
}

func TestImageHeavySessionBenchmark(t *testing.T) {
	if os.Getenv("DROI_IMAGE_HEAVY_BENCH") == "" {
		t.Skip("set DROI_IMAGE_HEAVY_BENCH=1 to run the image-heavy Session benchmark")
	}
	ui.TakeTurn(t)
	theme.RegisterFonts()

	fullFx := imgHeavyFullFixture(t)
	quarterFx := imgHeavyQuarterFixture(t)
	for name, fx := range map[string]*imgHeavyFixture{"full": fullFx, "quarter": quarterFx} {
		var b64 int64
		var pixels int64
		for _, im := range fx.images {
			b64 += int64(len(im.data))
			pixels += int64(im.w) * int64(im.h)
		}
		t.Logf("fixture %s: messages=%d retained=%d images=%d b64_mb=%.2f rgba_mb=%.2f scenario_mb=%.2f",
			name, len(fx.all), len(fx.retained), len(fx.images), float64(b64)/1e6, float64(pixels)*4/1e6, float64(len(fx.scenarioJSON))/1e6)
	}
	if len(fullFx.all) != 1100 || len(fullFx.retained) != 1022 || len(fullFx.images) != 135 {
		t.Fatalf("full fixture: messages=%d retained=%d images=%d", len(fullFx.all), len(fullFx.retained), len(fullFx.images))
	}
	if len(quarterFx.all) != 1100 || len(quarterFx.retained) != 1022 || len(quarterFx.images) != 34 {
		t.Fatalf("quarter fixture: messages=%d retained=%d images=%d", len(quarterFx.all), len(quarterFx.retained), len(quarterFx.images))
	}
	k := imgHeavyKit()

	// Warm fonts, text shaping and the harness with an untimed run.
	imgHeavyWaitIdle(runtime.NumGoroutine())
	_, _ = imgHeavyMeasureLoadScroll(t, fullFx, k)
	imgHeavyWaitIdle(runtime.NumGoroutine())
	fullDaemon, fullSID := imgHeavyStartDaemon(t, fullFx)
	_, _ = imgHeavyMeasureOpen(t, fullDaemon, fullSID, len(fullFx.retained), k)
	imgHeavyWaitIdle(runtime.NumGoroutine())

	imgHeavyRunChecks(t, fullFx, k)
	imgHeavyWaitIdle(runtime.NumGoroutine())
	baseG := runtime.NumGoroutine()

	collect := func(fx *imgHeavyFixture, d *fakedaemon.Daemon, sid string, label string) ([]imgHeavySample, []imgHeavyScrollResult) {
		var samples []imgHeavySample
		var scrolls []imgHeavyScrollResult
		for i := 0; i < imgHeavySamples; i++ {
			imgHeavyWaitIdle(baseG)
			s, sc := imgHeavyMeasureLoadScroll(t, fx, k)
			imgHeavyWaitIdle(baseG)
			fc, ob := imgHeavyMeasureOpen(t, d, sid, len(fx.retained), k)
			s.FirstContentMs, s.OpenBlockMs = fc, ob
			samples = append(samples, s)
			scrolls = append(scrolls, sc)
			imgHeavyValidateRows(t, fx, sc.rows, label, i)
			t.Logf("%s sample %d: max_frame_ms=%.1f thumb_rgba_mb=%.1f (base=%.1f levels=%.1f) load_ms=%.1f load_alloc_mb=%.1f open_block_ms=%.1f first_content_ms=%.1f pictures_ready_ms=%.1f",
				label, i, s.MaxFrameMs, s.ThumbRGBAMb, float64(sc.thumbBaseBytes)/1e6, float64(sc.thumbLevelBytes)/1e6,
				s.LoadMs, s.LoadAllocMb, s.OpenBlockMs, s.FirstContentMs, s.PicturesReadyMs)
			t.Logf("%s sample %d rows: %+v", label, i, sc.rows)
		}
		return samples, scrolls
	}

	fullSamples, _ := collect(fullFx, fullDaemon, fullSID, "full")

	quarterDaemon, quarterSID := imgHeavyStartDaemon(t, quarterFx)
	_, _ = imgHeavyMeasureOpen(t, quarterDaemon, quarterSID, len(quarterFx.retained), k)
	imgHeavyWaitIdle(runtime.NumGoroutine())
	quarterSamples, _ := collect(quarterFx, quarterDaemon, quarterSID, "quarter")

	report := func(label string, samples []imgHeavySample) {
		keys := []string{"max_frame_ms", "thumb_rgba_mb", "load_ms", "load_alloc_mb", "open_block_ms", "first_content_ms", "pictures_ready_ms"}
		get := func(s imgHeavySample, k string) float64 {
			switch k {
			case "max_frame_ms":
				return s.MaxFrameMs
			case "thumb_rgba_mb":
				return s.ThumbRGBAMb
			case "load_ms":
				return s.LoadMs
			case "load_alloc_mb":
				return s.LoadAllocMb
			case "open_block_ms":
				return s.OpenBlockMs
			case "first_content_ms":
				return s.FirstContentMs
			case "pictures_ready_ms":
				return s.PicturesReadyMs
			}
			return 0
		}
		for _, key := range keys {
			vals := make([]float64, len(samples))
			for i, s := range samples {
				vals[i] = get(s, key)
			}
			med, noise := imgHeavyMedianNoise(vals)
			t.Logf("METRIC %s %s median=%.3f noise=%.3f samples=%v", label, key, med, noise, vals)
		}
		t.Logf("METRIC %s checks_passed median=1 noise=0 samples=[1]", label)
	}
	report("full", fullSamples)
	report("quarter", quarterSamples)
}

func imgHeavyValidateRows(tb testing.TB, fx *imgHeavyFixture, rows []imgHeavyRowSummary, label string, sample int) {
	tb.Helper()
	want := map[string]int{}
	totalWant := 0
	for turn, count := range fx.imageCounts {
		if count == 0 {
			continue
		}
		reads := fx.turnTools[turn] - count
		want[fmt.Sprintf("Read %d files", reads)] = count
		totalWant += count
	}
	if len(rows) != len(want) {
		tb.Fatalf("%s sample %d: saw %d image rows, want %d: %+v", label, sample, len(rows), len(want), rows)
	}
	seen := map[string]bool{}
	total := 0
	for _, r := range rows {
		key := ""
		for k := range want {
			if strings.Contains(r.header, k) {
				key = k
				break
			}
		}
		if key == "" {
			tb.Fatalf("%s sample %d: row header %q does not match the synthetic turns: %+v", label, sample, r.header, rows)
		}
		if seen[key] {
			tb.Fatalf("%s sample %d: row %q appeared twice: %+v", label, sample, r.header, rows)
		}
		if r.total != want[key] {
			tb.Fatalf("%s sample %d: row %q has %d images, want %d", label, sample, r.header, r.total, want[key])
		}
		if r.shown < 1 || r.shown > r.total {
			tb.Fatalf("%s sample %d: row %q shows %d of %d images", label, sample, r.header, r.shown, r.total)
		}
		if r.hidden != 0 && r.shown+r.hidden != r.total {
			tb.Fatalf("%s sample %d: row %q shown %d + hidden %d != total %d", label, sample, r.header, r.shown, r.hidden, r.total)
		}
		seen[key] = true
		total += r.total
	}
	if total != totalWant {
		tb.Fatalf("%s sample %d: image total %d, want %d", label, sample, total, totalWant)
	}
}

func totalImagesOf(totals []int) int {
	n := 0
	for _, v := range totals {
		n += v
	}
	return n
}
