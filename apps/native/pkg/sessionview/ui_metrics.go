package sessionview

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/mdblocks"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// metricsBlock mounts a metrics or cards code block: a responsive strip of
// metric cards that follows the block's code as it streams.
func (m *Markdown) metricsBlock(k *kit.Kit, b *markdown.CodeBlockView) {
	info := b.Info
	dataMemo := ui.NewMemoFunc(func() mdblocks.MetricsData {
		return mdblocks.ParseMetrics(info, b.Code())
	}, mdblocks.EqualMetrics)
	ui.Dynamic(func() {
		data := dataMemo.Get()
		open := b.Open()
		renderMetrics(k, data, open)
	})
}

func renderMetrics(k *kit.Kit, data mdblocks.MetricsData, open bool) {
	t := k.T
	ui.Column().Style(s.Gap(k.Px(8)), s.MinWidth(0), s.AlignSelf(s.Stretch)).Children(func() {
		if data.Title != "" {
			k.Text(data.Title, 13, 18).Style(s.FontWeight(s.Semibold), s.TextColor(t.Foreground))
		}
		if len(data.Items) == 0 {
			msg := l10n.L("No metrics")
			if open {
				msg = l10n.L("Waiting for data…")
			}
			ui.Box().Style(
				theme.Surface(t.Card.Alpha(0.72), t.Border, k.Px(10)),
				s.Padding(k.Px(10), k.Px(12)), s.AlignSelf(s.Stretch),
			).Children(func() {
				k.Text(msg, 12, 18).Style(s.TextColor(t.MutedForeground))
			})
			return
		}
		ui.Row().Style(s.Wrap(true), s.Gap(k.Px(10)), s.Align(s.Stretch), s.MinWidth(0)).Children(func() {
			for _, item := range data.Items {
				metricCard(k, item)
			}
		})
	})
}

func metricCard(k *kit.Kit, item mdblocks.MetricItem) {
	t := k.T
	fg, bg := toneColors(k, item.Tone, item.Trend)
	label := item.Label
	if label == "" {
		label = l10n.L("Metric")
	}
	acc := label + ": " + item.Value
	if item.Delta != "" {
		acc += " " + item.Delta
	}
	card := ui.Column().Role(ui.RoleGroup).Label(acc).Style(
		theme.Surface(t.Card.Alpha(0.72), t.Border, k.Px(10)),
		s.Padding(k.Px(10), k.Px(12)), s.Gap(k.Px(4)),
		s.MinWidth(k.Px(140)), s.Basis(k.Px(170)), s.Grow(1), s.MaxWidth(k.Px(320)),
	)
	card.Children(func() {
		k.Text(label, 11, 16).Style(s.TextColor(t.MutedForeground), s.MinWidth(0))
		ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.Wrap(true), s.MinWidth(0)).Children(func() {
			k.Text(item.Value, 20, 26).Style(
				s.FontWeight(s.Semibold), s.TextColor(t.Foreground), s.FontFeatures("tnum"), s.MinWidth(0),
			)
			if item.Delta != "" {
				metricDeltaPill(k, item, fg, bg)
			}
		})
		if item.Note != "" {
			k.Text(item.Note, 11, 15).Style(s.TextColor(t.MutedForeground), s.MinWidth(0))
		}
	})
}

func metricDeltaPill(k *kit.Kit, item mdblocks.MetricItem, fg, bg s.Color) {
	pill := ui.Row().Role(ui.RoleStatus).Label(item.Delta).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(k.Px(3)),
		s.Padding(k.Px(2), k.Px(6)), s.Radius(k.Px(5)),
		s.Background(bg), s.NoShrink(true),
	)
	pill.Children(func() {
		switch item.Trend {
		case "up":
			k.Icon("trending-up", 12, fg)
		case "down":
			k.Icon("trending-down", 12, fg)
		}
		k.Text(item.Delta, 11, 15).Style(s.TextColor(fg), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.NoWrap(true))
	})
}
