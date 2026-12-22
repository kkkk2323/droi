package mdblocks

import (
	"encoding/json"
	"strings"
)

// MetricItem is one card of a metrics/cards block.
type MetricItem struct {
	Label string
	Value string
	Delta string
	Trend string // up, down, flat
	Tone  string // success, warning, error, info, muted
	Note  string
}

// MetricsData is a metrics/cards block's parsed content.
type MetricsData struct {
	Title string
	Items []MetricItem
	Key   string
}

// ParseMetrics reads a metrics/cards block: a JSON array of objects, a JSON
// object {"title","items"|"metrics"|"cards":[...]}, or NDJSON. A truncated
// last item while streaming is ignored.
func ParseMetrics(info, code string) MetricsData {
	meta := ParseMeta(info)
	d := MetricsData{Title: MetaString(meta, "title", "")}
	text := strings.TrimSpace(code)
	if text == "" {
		d.Key = metricsKey(d)
		return d
	}
	switch text[0] {
	case '[':
		if rows := parseMetricsArray(text); len(rows) > 0 {
			d.Items = rows
		}
	case '{':
		d.readObject(text)
	default:
		d.readLines(text)
	}
	if v := MetaString(meta, "title", ""); v != "" {
		d.Title = v
	}
	d.Key = metricsKey(d)
	return d
}

func (d *MetricsData) readObject(text string) {
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err == nil && m != nil {
		if v := cellText(m["title"]); v != "" {
			d.Title = v
		}
		for _, key := range []string{"items", "metrics", "cards"} {
			if arr, ok := m[key].([]any); ok {
				d.Items = metricsFromValues(arr)
				return
			}
		}
		// A single metric object.
		if item, ok := metricFromMap(m); ok {
			d.Items = []MetricItem{item}
		}
		return
	}
	// Streaming object: salvage title and complete items of the array.
	if v := extractString(text, "title"); v != "" {
		d.Title = v
	}
	for _, key := range []string{"items", "metrics", "cards"} {
		objs := extractObjects(text, key)
		if len(objs) == 0 {
			continue
		}
		var items []MetricItem
		for _, obj := range objs {
			if m, ok := decodeObject(obj); ok {
				if item, ok := metricFromMap(m); ok {
					items = append(items, item)
				}
			}
		}
		if len(items) > 0 {
			d.Items = items
			return
		}
	}
	if strings.Contains(text, "\n") {
		d.readLines(text)
	}
}

func (d *MetricsData) readLines(text string) {
	var items []MetricItem
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		m, ok := decodeObject(line)
		if !ok {
			if len(items) > 0 {
				break
			}
			continue
		}
		if item, ok := metricFromMap(m); ok {
			items = append(items, item)
		}
	}
	d.Items = items
}

func parseMetricsArray(text string) []MetricItem {
	var arr []any
	if err := json.Unmarshal([]byte(text), &arr); err == nil {
		return metricsFromValues(arr)
	}
	var items []MetricItem
	for _, obj := range splitTopLevelObjects(text) {
		m, ok := decodeObject(obj)
		if !ok {
			continue
		}
		if item, ok := metricFromMap(m); ok {
			items = append(items, item)
		}
	}
	return items
}

func metricsFromValues(arr []any) []MetricItem {
	var items []MetricItem
	for _, v := range arr {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if item, ok := metricFromMap(m); ok {
			items = append(items, item)
		}
	}
	return items
}

func metricFromMap(m map[string]any) (MetricItem, bool) {
	label := firstText(m, "label", "title", "name", "key")
	value := firstText(m, "value", "amount", "count", "total")
	if label == "" && value == "" {
		return MetricItem{}, false
	}
	item := MetricItem{
		Label: label,
		Value: value,
		Delta: firstText(m, "delta", "change"),
		Trend: strings.ToLower(firstText(m, "trend", "direction")),
		Tone:  strings.ToLower(firstText(m, "tone", "color", "status")),
		Note:  firstText(m, "note", "subtitle", "detail", "description"),
	}
	if item.Trend != "up" && item.Trend != "down" && item.Trend != "flat" {
		item.Trend = ""
	}
	switch item.Tone {
	case "success", "warning", "error", "info", "muted":
	default:
		item.Tone = ""
	}
	return item, true
}

func firstText(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s := cellText(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func metricsKey(d MetricsData) string {
	var b strings.Builder
	b.WriteString(d.Title)
	b.WriteByte(0x1f)
	for _, it := range d.Items {
		b.WriteString(it.Label)
		b.WriteByte(0x1e)
		b.WriteString(it.Value)
		b.WriteByte(0x1e)
		b.WriteString(it.Delta)
		b.WriteByte(0x1e)
		b.WriteString(it.Trend)
		b.WriteByte(0x1e)
		b.WriteString(it.Tone)
		b.WriteByte(0x1e)
		b.WriteString(it.Note)
		b.WriteByte(0x1f)
	}
	return b.String()
}

// EqualMetrics compares two parsed metrics blocks by their drawn content.
func EqualMetrics(a, b MetricsData) bool { return a.Key == b.Key }

// EqualPlot compares two parsed plots by their drawn content.
func EqualPlot(a, b PlotData) bool { return a.Key == b.Key }
