package sessionview

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

type railState uint8

const (
	railDone railState = iota
	railRunning
	railFailed
)

const (
	railDrawDuration  = 240 * time.Millisecond
	railPulseDuration = 1600 * time.Millisecond
	railFPS           = 30
)

type railMeta struct {
	call  *transcript.ToolCall
	first bool
	last  bool
}

// scriptNestedRow renders one virtualized nested call under a Script with a
// connected activity rail on the left and compact resource chips on the right.
func (v *View) scriptNestedRow(slot *rowSlot) {
	ui.DynamicOn(func() railMeta {
		r := slot.data.Get()
		return railMeta{call: r.call, first: r.first, last: r.last}
	}, func(m railMeta) {
		if m.call == nil {
			return
		}
		v.scriptRailRow(m.call, m.first, m.last)
	})
}

func (v *View) scriptRailRow(call *transcript.ToolCall, first, last bool) {
	k, t := v.look()
	res := v.result(call)
	state := railDone
	if res.IsError {
		state = railFailed
	} else if res.Pending {
		state = railRunning
	}
	topGap := k.Px(2)
	if first {
		topGap = 0
	}
	_, animateEnter := v.freshNested[call.Use.ID]
	ui.Row().Style(s.Align(s.Stretch)).Children(func() {
		v.scriptRailGutter(k, t, call.Use.ID, state, last, topGap, animateEnter)
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.PaddingTop(topGap)).Children(func() {
			if tool, ok := transcript.WorkstreamTool(call); ok {
				v.workstreamRow(call, tool)
				return
			}
			v.renderToolRowWith(call, toolRowOptions{nestedInScript: true})
		})
	})
}

// scriptRailHeaderStem connects the bottom of the Script's braces icon directly
// to the first nested row's upper rail segment when the Script detail panel is closed.
func scriptRailHeaderStem(k *kit.Kit, t *theme.Tokens) {
	var path ui.Path
	ui.Box().Style(s.Width(k.Px(18)), s.Height(k.Px(4)), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		cx := r.X + k.Px(7)
		wireW := max(float32(1.5), k.Px(1.5))
		path.Reset().MoveTo(cx, r.Y).LineTo(cx, r.Y+r.H)
		p.StrokePath(&path, wireW, t.ActivityRail)
	})
}

func (v *View) scriptRailGutter(k *kit.Kit, t *theme.Tokens, id string, state railState, last bool, topGap float32, animateEnter bool) {
	var wirePath, dotPath ui.Path
	ui.Box().Style(s.Width(k.Px(18)), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		now := p.Now()
		reduce := p.ReduceMotion()
		progress := float32(1)
		if animateEnter && !reduce {
			if v.nestedAnimAt == nil {
				v.nestedAnimAt = map[string]time.Time{}
			}
			start, ok := v.nestedAnimAt[id]
			if !ok {
				start = now
				v.nestedAnimAt[id] = start
			}
			elapsed := now.Sub(start)
			if elapsed < railDrawDuration {
				raw := float32(elapsed) / float32(railDrawDuration)
				if raw < 0 {
					raw = 0
				}
				inv := 1 - raw
				progress = 1 - inv*inv*inv
				paceRailGrid(p, railFPS)
			} else {
				delete(v.freshNested, id)
			}
		} else if animateEnter && reduce {
			delete(v.freshNested, id)
		}

		cx := r.X + k.Px(7)
		cy := r.Y + topGap + k.Px(14)
		dotR := k.Px(3.0)
		if state != railDone {
			dotR = k.Px(3.25)
		}
		wireW := max(float32(1.5), k.Px(1.5))
		gap := dotR + k.Px(1.75)

		upperColor := t.ActivityRail
		if state == railFailed {
			upperColor = t.Destructive.Alpha(0.45)
		}
		if cy-gap > r.Y {
			wirePath.Reset().MoveTo(cx, r.Y).LineTo(cx, cy-gap)
			if progress < 1 {
				if progress > 0 {
					p.StrokePath(wirePath.Trim(0, progress), wireW, upperColor)
					tipStart := max(float32(0), progress-0.35)
					p.StrokePath(wirePath.Trim(tipStart, progress), wireW, t.Tint.Alpha(0.85))
				}
			} else {
				p.StrokePath(&wirePath, wireW, upperColor)
			}
		}

		if !last && r.Y+r.H > cy+gap {
			wirePath.Reset().MoveTo(cx, cy+gap).LineTo(cx, r.Y+r.H)
			p.StrokePath(&wirePath, wireW, t.ActivityRail)
		}

		dotScale := float32(1)
		if progress < 1 {
			if progress <= 0.6 {
				dotScale = 0
			} else {
				dotScale = (progress - 0.6) / 0.4
			}
		}
		if dotScale <= 0 {
			return
		}

		switch state {
		case railRunning:
			if reduce {
				dotPath.Reset().Circle(cx, cy, (dotR+k.Px(2.5))*dotScale)
				p.FillPath(&dotPath, t.Tint.Alpha(0.18*dotScale))
			} else {
				paceRailGrid(p, railFPS)
				w := float32(now.UnixNano()%int64(railPulseDuration)) / float32(railPulseDuration)
				haloR := (dotR + k.Px(4.0)*w) * dotScale
				dotPath.Reset().Circle(cx, cy, haloR)
				p.FillPath(&dotPath, t.Tint.Alpha(0.32*(1-w)*dotScale))
			}
			dotPath.Reset().Circle(cx, cy, dotR*dotScale)
			p.FillPath(&dotPath, t.Tint)
		case railFailed:
			dotPath.Reset().Circle(cx, cy, dotR*dotScale)
			p.FillPath(&dotPath, t.Destructive.Alpha(dotScale))
		default:
			dotColor := t.ActivityRail
			if t.Dark {
				dotColor = t.Info.Alpha(0.75)
			}
			dotPath.Reset().Circle(cx, cy, dotR*dotScale)
			p.FillPath(&dotPath, dotColor.Alpha(dotScale))
		}
	})
}

func paceRailGrid(p *ui.Painter, fps float32) {
	step := int64(float32(time.Second) / fps)
	rem := p.Now().UnixNano() % step
	if rem > int64(time.Millisecond) && rem < step-int64(time.Millisecond) {
		p.RepaintAfter(time.Duration(step - rem))
		return
	}
	p.AnimationFrameRate(fps)
}

func (v *View) renderScriptChipSummary(defaultParts []transcript.SummaryPart, wantTarget string, targetTitle func() string) {
	k, t := v.look()
	partsFn := func() []transcript.SummaryPart {
		if wantTarget != "" {
			if tt := targetTitle(); tt != "" {
				return []transcript.SummaryPart{{Value: tt}}
			}
		}
		return defaultParts
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
		ui.DynamicOn(func() int { return len(partsFn()) }, func(count int) {
			if count == 0 {
				return
			}
			chipText := func() string {
				parts := partsFn()
				if len(parts) == 0 {
					return ""
				}
				if parts[0].Key != "" {
					return parts[0].Key + ": " + parts[0].Value
				}
				return parts[0].Value
			}
			ui.Row().Style(
				s.Align(s.Center),
				s.Background(t.ActivityChipBg),
				s.BorderWidth(1), s.BorderColor(t.ActivityChipBorder),
				s.Radius(k.Px(5)), s.Padding(k.Px(1), k.Px(6)),
				s.Shrink(1), s.MinWidth(0),
			).Children(func() {
				kit.TextOf(k, chipText, 11, 16).Tooltip(chipText).Style(
					s.Font(k.Mono), s.TextColor(t.Foreground.Alpha(0.85)),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})
			if count > 1 {
				restFn := func() []ui.Span {
					parts := partsFn()
					if len(parts) <= 1 {
						return nil
					}
					spans := make([]ui.Span, 0, 3*(len(parts)-1))
					for _, part := range parts[1:] {
						spans = append(spans, ui.Span{Text: " · ", Style: s.TextColor(t.MutedForeground.Alpha(0.5))})
						if part.Key != "" {
							spans = append(spans, ui.Span{Text: part.Key + ": ", Style: s.TextColor(t.MutedForeground.Alpha(0.6))})
						}
						spans = append(spans, ui.Span{Text: part.Value})
					}
					return spans
				}
				ui.Spans(restFn).Style(
					s.Font(k.Mono), s.FontSize(k.Px(11)), s.FixedLineHeight(k.Px(16)),
					s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			}
		})
	})
}
