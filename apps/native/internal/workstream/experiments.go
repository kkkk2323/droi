package workstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

// An Experiment (ADR 0043) is one attempt of an autoresearch run: a file an
// agent writes in the Shared Folder, in Factory's layout and field names,
// which a task links. The Host only reads them, for Clients to show.
const (
	experimentsDirName = "experiments"
	experimentLinkType = "experiment"
	// maxExperimentBytes bounds an Experiment's file: a record of a few
	// measures and notes, not a place for logs.
	maxExperimentBytes = 256 << 10
)

// experimentIDOf is the id of the Experiment whose file path names, flat in
// experiments/ (experiments/E-06.json) or in its task's folder there
// (experiments/TASK-1/E-06.json); "" for any other path.
func experimentIDOf(path string) string {
	segs := strings.Split(path, "/")
	if segs[0] != experimentsDirName || (len(segs) != 2 && len(segs) != 3) {
		return ""
	}
	if len(segs) == 3 && !taskIDRe.MatchString(segs[1]) {
		return ""
	}
	id, ok := strings.CutSuffix(segs[len(segs)-1], ".json")
	if !ok || !taskIDRe.MatchString(id) {
		return ""
	}
	return id
}

// experimentFile is an Experiment as it is on disk. A model writes it, so
// only what a Client cannot do without is asked of it: a JSON object whose
// id is the file's name. Keys it does not name pass.
type experimentFile struct {
	ID         string            `json:"id"`
	Title      string            `json:"title"`
	Status     string            `json:"status"`
	Hypothesis string            `json:"hypothesis"`
	Change     string            `json:"change"`
	Metrics    experimentMetrics `json:"metrics"`
	CostUSD    *float64          `json:"cost_usd"`
	Rank       *float64          `json:"rank"`
	Notes      string            `json:"notes"`
	Links      []json.RawMessage `json:"links"`
	CreatedAt  string            `json:"created_at"`
}

type experimentMetricFile struct {
	Label     string   `json:"label"`
	Unit      string   `json:"unit"`
	Direction string   `json:"direction"`
	Baseline  *float64 `json:"baseline"`
	Value     *float64 `json:"value"`
	Delta     *float64 `json:"delta"`
	Noise     *float64 `json:"noise"`
	Goal      *float64 `json:"goal"`
	Limit     *float64 `json:"limit"`
	Decimals  *float64 `json:"decimals"`
	Key       bool     `json:"key"`
}

// experimentMetrics are an Experiment's metrics in the order the file has
// them, which is the order of a Client's columns; a JSON object read into a
// map would lose it.
type experimentMetrics []gateway.WorkstreamExperimentMetric

func (m *experimentMetrics) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return errors.New("metrics is not an object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		name, _ := tok.(string)
		var f experimentMetricFile
		if err := dec.Decode(&f); err != nil {
			return fmt.Errorf("metric %q: %w", name, err)
		}
		label := strings.TrimSpace(f.Label)
		if label == "" {
			label = name
		}
		*m = append(*m, gateway.WorkstreamExperimentMetric{
			Name: name, Label: label, Unit: strings.TrimSpace(f.Unit), Direction: f.Direction,
			Baseline: f.Baseline, Value: f.Value, Delta: f.Delta, Noise: f.Noise, Goal: f.Goal, Limit: f.Limit,
			Decimals: wholeIn(f.Decimals, 0, 20), Key: f.Key,
		})
	}
	return nil
}

// wholeIn is v as a whole number from min to max; nil for any other value,
// which a Client then shows as if the file had none.
func wholeIn(v *float64, min, max float64) *int {
	if v == nil || *v != math.Trunc(*v) || *v < min || *v > max {
		return nil
	}
	n := int(*v)
	return &n
}

// experimentLink is one of an Experiment's links as a task's link: Factory's
// form, a key for each kind, or Droi's own, which the task tools teach the
// model. A link of a kind neither names is left out.
func experimentLink(raw json.RawMessage) (gateway.WorkstreamTaskLink, bool) {
	var own gateway.WorkstreamTaskLink
	if json.Unmarshal(raw, &own) == nil && own.Type != "" && own.Value != "" {
		return own, true
	}
	var by map[string]json.RawMessage
	if json.Unmarshal(raw, &by) != nil {
		return gateway.WorkstreamTaskLink{}, false
	}
	for _, kind := range []string{"session_id", "pr_url"} {
		var value string
		if v, ok := by[kind]; ok && json.Unmarshal(v, &value) == nil && value != "" {
			return gateway.WorkstreamTaskLink{Type: kind, Value: value}, true
		}
	}
	for _, kind := range []string{"document", "url", experimentLinkType} {
		var at struct {
			Path  string `json:"path"`
			URL   string `json:"url"`
			Label string `json:"label"`
		}
		if v, ok := by[kind]; ok && json.Unmarshal(v, &at) == nil {
			if value := at.Path + at.URL; value != "" {
				return gateway.WorkstreamTaskLink{Type: kind, Value: value, Label: at.Label}, true
			}
		}
	}
	return gateway.WorkstreamTaskLink{}, false
}

// parseExperiment is the Experiment in raw, the file at path.
func parseExperiment(path string, raw []byte) (gateway.WorkstreamExperiment, error) {
	if trimmed := bytes.TrimSpace(raw); !json.Valid(trimmed) {
		return gateway.WorkstreamExperiment{}, errors.New("it is not JSON")
	} else if len(trimmed) == 0 || trimmed[0] != '{' {
		return gateway.WorkstreamExperiment{}, errors.New("it is not a JSON object")
	}
	var f experimentFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return gateway.WorkstreamExperiment{}, errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	if id := experimentIDOf(path); f.ID != id {
		return gateway.WorkstreamExperiment{}, fmt.Errorf("its id is %q, and the file's name says %q", f.ID, id)
	}
	e := gateway.WorkstreamExperiment{
		ID: f.ID, Path: path, Title: strings.TrimSpace(f.Title), Status: strings.TrimSpace(f.Status),
		Hypothesis: f.Hypothesis, Change: f.Change, Metrics: f.Metrics,
		CostUSD: f.CostUSD, Rank: wholeIn(f.Rank, 1, math.MaxInt32), Notes: f.Notes, CreatedAt: f.CreatedAt,
	}
	for _, raw := range f.Links {
		if l, ok := experimentLink(raw); ok {
			e.Links = append(e.Links, l)
		}
	}
	return e, nil
}

// ListExperiments implements gateway.WorkstreamExperimentStore: the
// Experiments the task links, in the order of its links, and the linked files
// that are not one, each with why.
func (c *Coordinator) ListExperiments(_ context.Context, wsID, taskID string) (gateway.WorkstreamExperiments, error) {
	out := gateway.WorkstreamExperiments{Experiments: []gateway.WorkstreamExperiment{}, Unreadable: []gateway.WorkstreamExperimentUnreadable{}}
	if _, err := c.sharedRootFor(wsID); err != nil {
		return out, err
	}
	task, err := c.readTask(wsID, taskID)
	if err != nil {
		return out, refuse("%s", err.Error())
	}
	for _, l := range task.Links {
		if l.Type != experimentLinkType {
			continue
		}
		e, err := c.readExperiment(wsID, l.Value)
		if err != nil {
			out.Unreadable = append(out.Unreadable, gateway.WorkstreamExperimentUnreadable{Path: l.Value, Reason: err.Error()})
			continue
		}
		out.Experiments = append(out.Experiments, e)
	}
	return out, nil
}

func (c *Coordinator) readExperiment(wsID, path string) (gateway.WorkstreamExperiment, error) {
	if experimentIDOf(path) == "" {
		return gateway.WorkstreamExperiment{}, errors.New("it is not an experiment's path")
	}
	_, raw, info, err := c.readSharedRegular(wsID, path, maxExperimentBytes)
	if err != nil {
		return gateway.WorkstreamExperiment{}, err
	}
	e, err := parseExperiment(path, raw)
	if err != nil {
		return gateway.WorkstreamExperiment{}, err
	}
	e.ModifiedAtMs = info.ModTime().UnixMilli()
	return e, nil
}
