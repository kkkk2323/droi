package mdblocks

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// PlotSeries is one named series of a plot.
type PlotSeries struct {
	Name   string
	Values []float64
}

// PlotData is a plot block's parsed content. Key is a canonical digest of
// everything drawn, for memo equality.
type PlotData struct {
	Type     string
	Title    string
	Subtitle string
	Unit     string
	Height   float32
	Labels   []string
	Series   []PlotSeries
	Key      string
}

// HasData reports whether there is at least one finite value to draw.
func (p PlotData) HasData() bool {
	for _, s := range p.Series {
		for _, v := range s.Values {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				return true
			}
		}
	}
	return false
}

// ParsePlot reads a plot block from its fence info and code. It accepts a
// JSON array of objects, a structured JSON object ({"type","title","x",
// "series":[{"name","values"}]}), NDJSON and CSV/TSV with a header.
func ParsePlot(info, code string) PlotData {
	meta := ParseMeta(info)
	p := PlotData{
		Type:     strings.ToLower(MetaString(meta, "type", "line")),
		Title:    MetaString(meta, "title", ""),
		Subtitle: MetaString(meta, "subtitle", ""),
		Unit:     MetaString(meta, "unit", ""),
		Height:   MetaFloat(meta, "height", 220),
	}
	if p.Height < 100 {
		p.Height = 100
	}
	if p.Height > 600 {
		p.Height = 600
	}
	if p.Type != "line" && p.Type != "area" && p.Type != "bar" && p.Type != "pie" {
		p.Type = "line"
	}
	text := strings.TrimSpace(code)
	if text == "" {
		p.Key = plotKey(p)
		return p
	}
	switch text[0] {
	case '[':
		p.readJSONArray(text)
	case '{':
		p.readJSONObjectOrLines(text)
	default:
		if isDelimited(text) {
			p.readDelimited(text)
		} else if !p.readNDJSON(text) {
			p.readDelimited(text)
		}
	}
	// Meta wins over the data's own fields when given.
	if v := MetaString(meta, "type", ""); v != "" {
		v = strings.ToLower(v)
		if v == "line" || v == "area" || v == "bar" || v == "pie" {
			p.Type = v
		}
	}
	if v := MetaString(meta, "title", ""); v != "" {
		p.Title = v
	}
	if v := MetaString(meta, "subtitle", ""); v != "" {
		p.Subtitle = v
	}
	if v := MetaString(meta, "unit", ""); v != "" {
		p.Unit = v
	}
	p.normalize()
	p.Key = plotKey(p)
	return p
}

func (p *PlotData) normalize() {
	if len(p.Series) == 0 {
		return
	}
	// Labels default to 1..n from the longest series.
	n := 0
	for _, s := range p.Series {
		if len(s.Values) > n {
			n = len(s.Values)
		}
	}
	for len(p.Labels) < n {
		p.Labels = append(p.Labels, strconv.Itoa(len(p.Labels)+1))
	}
	for i := range p.Series {
		if p.Series[i].Name == "" {
			if len(p.Series) == 1 {
				p.Series[i].Name = "Value"
			} else {
				p.Series[i].Name = fmt.Sprintf("Series %d", i+1)
			}
		}
		for len(p.Series[i].Values) < n {
			p.Series[i].Values = append(p.Series[i].Values, math.NaN())
		}
	}
}

func (p *PlotData) readJSONArray(text string) {
	var raw []any
	if err := json.Unmarshal([]byte(text), &raw); err == nil {
		p.readArray(raw)
		return
	}
	// Streaming array: keep each complete object, and salvage the last one.
	var rows []map[string]any
	for _, obj := range splitTopLevelObjects(text) {
		if m, ok := decodeObject(obj); ok {
			rows = append(rows, m)
		}
	}
	if len(rows) > 0 {
		p.readRows(rows)
		return
	}
	// Array of numbers or strings, possibly truncated.
	p.readScalarArray(text)
}

func (p *PlotData) readScalarArray(text string) {
	raws := splitTopLevelValues(text)
	if len(raws) == 0 {
		return
	}
	var nums []float64
	var strs []string
	numeric := true
	for _, raw := range raws {
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			continue
		}
		if f, ok := parseNumber(v); ok {
			nums = append(nums, f)
			strs = append(strs, cellText(v))
		} else {
			numeric = false
			strs = append(strs, cellText(v))
		}
	}
	if len(strs) == 0 {
		return
	}
	if numeric && len(nums) == len(strs) {
		p.Labels = make([]string, len(nums))
		for i := range nums {
			p.Labels[i] = strconv.Itoa(i + 1)
		}
		p.Series = []PlotSeries{{Name: "Value", Values: nums}}
	}
}

func (p *PlotData) readArray(raw []any) {
	if len(raw) == 0 {
		return
	}
	var rows []map[string]any
	for _, v := range raw {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, m)
	}
	if len(rows) == len(raw) {
		p.readRows(rows)
		return
	}
	// Array of numbers or strings.
	var nums []float64
	var strs []string
	numeric := true
	for _, v := range raw {
		if f, ok := parseNumber(v); ok {
			nums = append(nums, f)
			strs = append(strs, cellText(v))
		} else {
			numeric = false
			strs = append(strs, cellText(v))
		}
	}
	if numeric && len(nums) == len(strs) {
		p.Labels = make([]string, len(nums))
		for i := range nums {
			p.Labels[i] = strconv.Itoa(i + 1)
		}
		p.Series = []PlotSeries{{Name: "Value", Values: nums}}
	}
}

func (p *PlotData) readJSONObjectOrLines(text string) {
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err == nil && m != nil {
		if isStructuredPlot(m) {
			p.readStructured(m)
		} else {
			p.readRows([]map[string]any{m})
		}
		return
	}
	if p.readNDJSON(text) {
		return
	}
	p.readStructuredPrefix(text)
}

func isStructuredPlot(m map[string]any) bool {
	for _, k := range []string{"x", "labels", "categories", "series", "datasets"} {
		if _, ok := m[k].([]any); ok {
			return true
		}
	}
	// data and rows are structured only when they hold row objects; a
	// single row may have a scalar field of either name.
	for _, k := range []string{"data", "rows"} {
		if arr, ok := m[k].([]any); ok {
			for _, v := range arr {
				if _, ok := v.(map[string]any); ok {
					return true
				}
			}
		}
	}
	return false
}

func (p *PlotData) readStructured(m map[string]any) {
	if v := cellText(m["type"]); v != "" {
		v = strings.ToLower(v)
		if v == "line" || v == "area" || v == "bar" || v == "pie" {
			p.Type = v
		}
	}
	if v := cellText(m["title"]); v != "" {
		p.Title = v
	}
	if v := cellText(m["subtitle"]); v != "" {
		p.Subtitle = v
	}
	if v := cellText(m["unit"]); v != "" {
		p.Unit = v
	}
	if f, ok := parseNumber(m["height"]); ok && f >= 100 && f <= 600 {
		p.Height = float32(f)
	}
	for _, key := range []string{"x", "labels", "categories"} {
		if arr, ok := m[key].([]any); ok && len(arr) > 0 {
			p.Labels = jsonStrings(arr)
			break
		}
	}
	if s := parseSeriesList(m["series"]); len(s) > 0 {
		p.Series = s
		return
	}
	if s := parseSeriesList(m["datasets"]); len(s) > 0 {
		p.Series = s
		return
	}
	for _, key := range []string{"data", "rows"} {
		if arr, ok := m[key].([]any); ok && len(arr) > 0 {
			if rows := objectsOf(arr); len(rows) > 0 {
				p.readRows(rows)
				return
			}
			if len(arr) == 1 {
				if nested, ok := arr[0].([]any); ok {
					if rows := objectsOf(nested); len(rows) > 0 {
						p.readRows(rows)
						return
					}
				}
			}
		}
	}
	if vals, ok := m["values"].([]any); ok {
		p.Series = []PlotSeries{{Name: "Value", Values: jsonNumbers(vals)}}
	}
}

func (p *PlotData) readStructuredPrefix(text string) {
	if v := strings.ToLower(extractString(text, "type")); v == "line" || v == "area" || v == "bar" || v == "pie" {
		p.Type = v
	}
	if v := extractString(text, "title"); v != "" {
		p.Title = v
	}
	if v := extractString(text, "subtitle"); v != "" {
		p.Subtitle = v
	}
	if v := extractString(text, "unit"); v != "" {
		p.Unit = v
	}
	if f, ok := extractNumber(text, "height"); ok && f >= 100 && f <= 600 {
		p.Height = float32(f)
	}
	for _, key := range []string{"x", "labels", "categories"} {
		if arr := extractArray(text, key); len(arr) > 0 {
			p.Labels = jsonStrings(arr)
			break
		}
	}
	for _, key := range []string{"series", "datasets"} {
		objs := extractObjects(text, key)
		if len(objs) == 0 {
			continue
		}
		var series []PlotSeries
		for _, obj := range objs {
			name := extractString(obj, "name")
			vals := extractArray(obj, "values")
			if len(vals) == 0 {
				vals = extractArray(obj, "data")
			}
			series = append(series, PlotSeries{Name: name, Values: jsonNumbers(vals)})
		}
		if len(series) > 0 {
			p.Series = series
			return
		}
	}
	for _, key := range []string{"data", "rows"} {
		objs := extractObjects(text, key)
		if len(objs) == 0 {
			continue
		}
		var rows []map[string]any
		for _, obj := range objs {
			if m, ok := decodeObject(obj); ok {
				rows = append(rows, m)
			}
		}
		if len(rows) > 0 {
			p.readRows(rows)
			return
		}
	}
}

func objectsOf(arr []any) []map[string]any {
	var out []map[string]any
	for _, v := range arr {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func parseSeriesList(v any) []PlotSeries {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	var out []PlotSeries
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := cellText(m["name"])
		vals, ok := m["values"].([]any)
		if !ok {
			vals, _ = m["data"].([]any)
		}
		if vals == nil {
			continue
		}
		out = append(out, PlotSeries{Name: name, Values: jsonNumbers(vals)})
	}
	return out
}

func (p *PlotData) readNDJSON(text string) bool {
	lines := strings.Split(text, "\n")
	var rows []map[string]any
	for _, line := range lines {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		m, ok := decodeObject(line)
		if !ok {
			// A trailing incomplete line while streaming ends the data read.
			if len(rows) > 0 {
				break
			}
			return false
		}
		rows = append(rows, m)
	}
	if len(rows) == 0 {
		return false
	}
	// A series list in NDJSON, as {"name":"p50","values":[...]}.
	series := parseSeriesListMaps(rows)
	if len(series) > 0 {
		p.Series = series
		return true
	}
	p.readRows(rows)
	return true
}

func parseSeriesListMaps(rows []map[string]any) []PlotSeries {
	var out []PlotSeries
	for _, m := range rows {
		vals, ok := m["values"].([]any)
		if !ok {
			return nil
		}
		out = append(out, PlotSeries{Name: cellText(m["name"]), Values: jsonNumbers(vals)})
	}
	return out
}

func (p *PlotData) readRows(rows []map[string]any) {
	if len(rows) == 0 {
		return
	}
	// A series list, as [{"name":"p50","values":[...]}].
	if s := parseSeriesListMaps(rows); len(s) > 0 {
		p.Series = s
		return
	}
	var keys []string
	seen := map[string]bool{}
	numeric := map[string]bool{}
	for _, row := range rows {
		for k, v := range row {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
			if _, ok := parseNumber(v); ok {
				numeric[k] = true
			}
		}
	}
	// Map iteration order is random; sort the keys so a stream's series
	// keep one order and their colors do not jump.
	sort.Strings(keys)
	labelKey := ""
	for _, pref := range []string{"x", "label", "name", "date", "time", "category", "month", "day", "week"} {
		if seen[pref] {
			labelKey = pref
			break
		}
	}
	if labelKey == "" {
		for _, k := range keys {
			if !numeric[k] {
				labelKey = k
				break
			}
		}
	}
	var seriesKeys []string
	for _, k := range keys {
		if numeric[k] && k != labelKey {
			seriesKeys = append(seriesKeys, k)
		}
	}
	if len(seriesKeys) == 0 {
		// A row with one numeric value and a label: the value is the series.
		for _, k := range keys {
			if numeric[k] {
				seriesKeys = append(seriesKeys, k)
			}
		}
	}
	if len(seriesKeys) == 0 {
		return
	}
	// Pie rows {"name":"A","value":10}: use value as the series name.
	if p.Type == "pie" && len(seriesKeys) == 1 && seriesKeys[0] == "value" {
		seriesKeys[0] = "Value"
	}
	labels := make([]string, len(rows))
	series := make([]PlotSeries, len(seriesKeys))
	for j, k := range seriesKeys {
		series[j].Name = k
		series[j].Values = make([]float64, len(rows))
	}
	for i, row := range rows {
		if labelKey != "" {
			labels[i] = cellText(row[labelKey])
		} else {
			labels[i] = strconv.Itoa(i + 1)
		}
		for j, k := range seriesKeys {
			orig := k
			if k == "Value" && p.Type == "pie" {
				orig = "value"
			}
			series[j].Values[i] = numberOrNaN(row[orig])
		}
	}
	p.Labels = labels
	p.Series = series
}

func isDelimited(text string) bool {
	first := text
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	return strings.ContainsRune(first, '\t') || strings.ContainsRune(first, ',')
}

func (p *PlotData) readDelimited(text string) {
	first := text
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	comma := ','
	if strings.ContainsRune(first, '\t') {
		comma = '\t'
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = comma
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true
	header, err := r.Read()
	if err != nil || len(header) == 0 {
		return
	}
	names := make([]string, len(header))
	for i := range header {
		names[i] = strings.TrimSpace(header[i])
	}
	var labels []string
	values := make([][]float64, len(names))
	for i := range values {
		values[i] = []float64{}
	}
	for {
		row, err := r.Read()
		if err != nil {
			break
		}
		if len(row) == 0 {
			continue
		}
		labels = append(labels, strings.TrimSpace(row[0]))
		for j := 1; j < len(names); j++ {
			v := math.NaN()
			if j < len(row) {
				if f, ok := parseNumber(row[j]); ok {
					v = f
				}
			}
			values[j] = append(values[j], v)
		}
	}
	if len(labels) == 0 {
		return
	}
	p.Labels = labels
	for j := 1; j < len(names); j++ {
		name := names[j]
		if name == "" {
			name = fmt.Sprintf("Series %d", j)
		}
		p.Series = append(p.Series, PlotSeries{Name: name, Values: values[j]})
	}
}

func plotKey(p PlotData) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%s|%s|%.0f|", p.Type, p.Title, p.Subtitle, p.Unit, p.Height)
	for _, l := range p.Labels {
		b.WriteString(l)
		b.WriteByte(0x1f)
	}
	b.WriteByte('|')
	for _, s := range p.Series {
		b.WriteString(s.Name)
		b.WriteByte(0x1e)
		for _, v := range s.Values {
			b.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
			b.WriteByte(',')
		}
		b.WriteByte(0x1f)
	}
	return b.String()
}
