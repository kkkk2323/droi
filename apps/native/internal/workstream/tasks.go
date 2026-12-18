package workstream

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

const (
	tasksDirName         = "tasks"
	taskFileName         = "task.json"
	taskNextFileName     = ".next"
	maxTaskTitle         = 300
	maxTaskNotes         = 10000
	maxTaskFieldKeys     = 24
	maxTaskFieldsBytes   = 64 << 10
	maxTaskLinkValue     = 2000
	maxTaskLinkLabel     = 200
	maxTaskStatusHistory = 100
)

var (
	taskIDRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	taskKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	taskNumRe = regexp.MustCompile(`^TASK-([0-9]+)$`)
)

// TaskStatus values aligned with droid 1.27.0 WorkstreamTaskStatus.
const (
	TaskTodo       = "todo"
	TaskInProgress = "in_progress"
	TaskInReview   = "in_review"
	TaskDone       = "done"
	TaskCanceled   = "canceled"
)

// TaskStatusEntry records one status/stage transition.
type TaskStatusEntry struct {
	Status string `json:"status"`
	Stage  string `json:"stage,omitempty"`
	By     string `json:"by,omitempty"`
	At     string `json:"at"`
}

// TaskRecord is the on-disk JSON representation of a Workstream task.
type TaskRecord struct {
	ID            string                       `json:"id"`
	Title         string                       `json:"title"`
	Notes         string                       `json:"notes,omitempty"`
	Status        string                       `json:"status"`
	Stage         string                       `json:"stage,omitempty"`
	Fields        map[string]any               `json:"fields,omitempty"`
	Links         []gateway.WorkstreamTaskLink `json:"links,omitempty"`
	Version       int                          `json:"version"`
	CreatedAt     string                       `json:"createdAt"`
	UpdatedAt     string                       `json:"updatedAt"`
	StatusHistory []TaskStatusEntry            `json:"statusHistory,omitempty"`
}

func (r TaskRecord) toGateway() gateway.WorkstreamTask {
	return gateway.WorkstreamTask{
		ID:        r.ID,
		Title:     r.Title,
		Notes:     r.Notes,
		Status:    r.Status,
		Stage:     r.Stage,
		Fields:    r.Fields,
		Links:     r.Links,
		Version:   r.Version,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

func (c *Coordinator) taskMutex(wsID string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taskMu == nil {
		c.taskMu = map[string]*sync.Mutex{}
	}
	m := c.taskMu[wsID]
	if m == nil {
		m = &sync.Mutex{}
		c.taskMu[wsID] = m
	}
	return m
}

func (c *Coordinator) tasksDir(wsID string) string {
	return filepath.Join(c.SharedFolder(wsID), tasksDirName)
}

// checkedTasksDir returns the real path of shared/tasks for wsID after
// rejecting any symlink on the tasks directory itself or escape outside the
// Workstream's Shared Folder. When create is false and tasks does not exist,
// it returns os.ErrNotExist.
func (c *Coordinator) checkedTasksDir(wsID string, create bool) (string, error) {
	realRoot, err := c.sharedRootFor(wsID)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(realRoot, tasksDirName)
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return "", os.ErrNotExist
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		fi, err = os.Lstat(dir)
	}
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return "", refuse("The tasks directory is not a plain folder.")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !insideRoot(realRoot, resolved) {
		return "", refuse("The tasks directory escapes the shared folder.")
	}
	return resolved, nil
}

// checkedTaskDir validates tasks/<id> inside tasksRoot without following symlinks.
func checkedTaskDir(tasksRoot, id string) (string, error) {
	dir := filepath.Join(tasksRoot, id)
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return "", errors.New("the task's folder is not a folder")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !insideRoot(tasksRoot, resolved) {
		return "", refuse("Task %s escapes the shared folder.", id)
	}
	return resolved, nil
}

func validTaskStatus(s string) bool {
	switch s {
	case TaskTodo, TaskInProgress, TaskInReview, TaskDone, TaskCanceled:
		return true
	}
	return false
}

func validateTaskID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if !taskIDRe.MatchString(id) {
		return "", fmt.Errorf("invalid task_id %q", id)
	}
	return id, nil
}

func validateTaskFields(fields map[string]any) error {
	if len(fields) > maxTaskFieldKeys {
		return fmt.Errorf("task fields exceed %d keys", maxTaskFieldKeys)
	}
	for k := range fields {
		if !taskKeyRe.MatchString(k) {
			return fmt.Errorf("invalid task field key %q", k)
		}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if len(b) > maxTaskFieldsBytes {
		return fmt.Errorf("task fields exceed %d bytes", maxTaskFieldsBytes)
	}
	return nil
}

func validateTaskLinks(links []gateway.WorkstreamTaskLink) ([]gateway.WorkstreamTaskLink, error) {
	out := make([]gateway.WorkstreamTaskLink, 0, len(links))
	for _, l := range links {
		l.Type = strings.TrimSpace(l.Type)
		l.Value = strings.TrimSpace(l.Value)
		l.Label = strings.TrimSpace(l.Label)
		switch l.Type {
		case "session_id", "pr_url", "document", "url":
		case experimentLinkType:
			if experimentIDOf(l.Value) == "" {
				return nil, fmt.Errorf("an experiment link names an experiment's file in the shared folder, %s/<task id>/<id>.json or %[1]s/<id>.json, not %q", experimentsDirName, l.Value)
			}
		default:
			return nil, fmt.Errorf("invalid link type %q", l.Type)
		}
		if l.Value == "" || utf8.RuneCountInString(l.Value) > maxTaskLinkValue {
			return nil, fmt.Errorf("invalid link value for %s", l.Type)
		}
		if utf8.RuneCountInString(l.Label) > maxTaskLinkLabel {
			return nil, fmt.Errorf("link label exceeds %d characters", maxTaskLinkLabel)
		}
		out = append(out, l)
	}
	return out, nil
}

func mergeTaskLinks(existing, add []gateway.WorkstreamTaskLink) []gateway.WorkstreamTaskLink {
	out := slices.Clone(existing)
	for _, a := range add {
		found := false
		for i := range out {
			if out[i].Type == a.Type && out[i].Value == a.Value {
				if a.Label != "" {
					out[i].Label = a.Label
				}
				found = true
				break
			}
		}
		if !found {
			out = append(out, a)
		}
	}
	return out
}

func removeTaskLinks(existing, remove []gateway.WorkstreamTaskLink) []gateway.WorkstreamTaskLink {
	out := make([]gateway.WorkstreamTaskLink, 0, len(existing))
	for _, l := range existing {
		drop := false
		for _, r := range remove {
			if l.Type == strings.TrimSpace(r.Type) && l.Value == strings.TrimSpace(r.Value) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, l)
		}
	}
	return out
}

// readTaskFile reads a task's record. Agents write in the Shared Folder with
// their own file tools, so the record can be anything: one that is not a
// plain file in a plain folder, or is larger than a Shared Folder file can
// be, is refused rather than followed out of the folder or read whole.
func readTaskFile(path string) (TaskRecord, error) {
	if fi, err := os.Lstat(filepath.Dir(path)); err == nil && !fi.IsDir() {
		return TaskRecord{}, errors.New("the task's folder is not a folder")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return TaskRecord{}, err
	}
	if !fi.Mode().IsRegular() {
		return TaskRecord{}, fmt.Errorf("%s is not a regular file", taskFileName)
	}
	if fi.Size() > maxSharedFileBytes {
		return TaskRecord{}, fmt.Errorf("%s is larger than %d bytes", taskFileName, maxSharedFileBytes)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return TaskRecord{}, err
	}
	var rec TaskRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return TaskRecord{}, err
	}
	if rec.ID == "" {
		return TaskRecord{}, errors.New("missing task id")
	}
	return rec, nil
}

func writeTaskFile(dir string, rec TaskRecord) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicFile(dir, taskFileName, append(b, '\n'))
}

func nextTaskNumber(root string) (int, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return 0, err
	}
	next := 1
	if b, err := os.ReadFile(filepath.Join(root, taskNextFileName)); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n > next {
			next = n
		}
	}
	entries, err := os.ReadDir(root)
	if err == nil {
		// Whatever has a task's name takes its number, a folder or not, so
		// a new task is never written through a link an agent left there.
		for _, e := range entries {
			if m := taskNumRe.FindStringSubmatch(e.Name()); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil && n >= next {
					next = n + 1
				}
			}
		}
	}
	if err := writeAtomicFile(root, taskNextFileName, []byte(strconv.Itoa(next+1)+"\n")); err != nil {
		return 0, err
	}
	return next, nil
}

type taskCreateInput struct {
	Title  string
	Notes  string
	Status string
	Stage  string
	Fields map[string]any
	Links  []gateway.WorkstreamTaskLink
}

func (c *Coordinator) createTask(wsID string, in taskCreateInput) (gateway.WorkstreamTask, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" || utf8.RuneCountInString(title) > maxTaskTitle {
		return gateway.WorkstreamTask{}, fmt.Errorf("task title must be 1..%d characters", maxTaskTitle)
	}
	if utf8.RuneCountInString(in.Notes) > maxTaskNotes {
		return gateway.WorkstreamTask{}, fmt.Errorf("task notes exceed %d characters", maxTaskNotes)
	}
	status := cmp.Or(strings.TrimSpace(in.Status), TaskTodo)
	if !validTaskStatus(status) {
		return gateway.WorkstreamTask{}, fmt.Errorf("invalid task status %q", status)
	}
	if len(in.Fields) > 0 {
		if err := validateTaskFields(in.Fields); err != nil {
			return gateway.WorkstreamTask{}, err
		}
	}
	links, err := validateTaskLinks(in.Links)
	if err != nil {
		return gateway.WorkstreamTask{}, err
	}

	m := c.taskMutex(wsID)
	m.Lock()
	defer m.Unlock()

	root, err := c.checkedTasksDir(wsID, true)
	if err != nil {
		return gateway.WorkstreamTask{}, err
	}
	num, err := nextTaskNumber(root)
	if err != nil {
		return gateway.WorkstreamTask{}, err
	}
	id := fmt.Sprintf("TASK-%d", num)
	now := c.now()
	stage := strings.TrimSpace(in.Stage)
	rec := TaskRecord{
		ID:        id,
		Title:     title,
		Notes:     in.Notes,
		Status:    status,
		Stage:     stage,
		Fields:    in.Fields,
		Links:     mergeTaskLinks(nil, links),
		Version:   1,
		CreatedAt: now,
		UpdatedAt: now,
		StatusHistory: []TaskStatusEntry{{
			Status: status,
			Stage:  stage,
			At:     now,
		}},
	}
	if err := writeTaskFile(filepath.Join(root, id), rec); err != nil {
		return gateway.WorkstreamTask{}, err
	}
	c.changed()
	return rec.toGateway(), nil
}

func (c *Coordinator) readTask(wsID, taskID string) (gateway.WorkstreamTask, error) {
	id, err := validateTaskID(taskID)
	if err != nil {
		return gateway.WorkstreamTask{}, err
	}
	m := c.taskMutex(wsID)
	m.Lock()
	defer m.Unlock()

	root, err := c.checkedTasksDir(wsID, false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return gateway.WorkstreamTask{}, fmt.Errorf("task %s not found", id)
		}
		return gateway.WorkstreamTask{}, err
	}
	dir, err := checkedTaskDir(root, id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return gateway.WorkstreamTask{}, fmt.Errorf("task %s not found", id)
		}
		return gateway.WorkstreamTask{}, err
	}
	rec, err := readTaskFile(filepath.Join(dir, taskFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return gateway.WorkstreamTask{}, fmt.Errorf("task %s not found", id)
		}
		return gateway.WorkstreamTask{}, err
	}
	return rec.toGateway(), nil
}

// UpdateTask implements gateway.WorkstreamTaskEditor for edits made by the user
// in a Client. It records status/stage transitions with by: "user" and refuses
// stale versions with *gateway.ConflictError.
func (c *Coordinator) UpdateTask(_ context.Context, req gateway.UpdateWorkstreamTaskRequest) (gateway.WorkstreamTask, error) {
	c.mu.Lock()
	w := c.all[req.WorkstreamID]
	c.mu.Unlock()
	if w == nil {
		return gateway.WorkstreamTask{}, refuse("There is no workstream %s.", req.WorkstreamID)
	}
	if req.Version <= 0 {
		return gateway.WorkstreamTask{}, refuse("Task version must be positive.")
	}
	ver := req.Version
	in := taskUpdateInput{
		TaskID:          req.TaskID,
		Title:           req.Title,
		Notes:           req.Notes,
		Status:          req.Status,
		Stage:           req.Stage,
		ClearStage:      req.Stage != nil && strings.TrimSpace(*req.Stage) == "",
		ExpectedVersion: &ver,
		By:              "user",
	}
	updated, err := c.updateTask(req.WorkstreamID, in)
	if err != nil {
		var conflict *gateway.ConflictError
		if errors.As(err, &conflict) {
			return gateway.WorkstreamTask{}, err
		}
		return gateway.WorkstreamTask{}, refuse("%s", err.Error())
	}
	return updated, nil
}

// ListTasks implements gateway.WorkstreamTaskStore.
func (c *Coordinator) ListTasks(_ context.Context, wsID string, statuses []string) ([]gateway.WorkstreamTask, error) {
	c.mu.Lock()
	w := c.all[wsID]
	c.mu.Unlock()
	if w == nil {
		return nil, refuse("There is no workstream %s.", wsID)
	}
	for _, s := range statuses {
		if !validTaskStatus(s) {
			return nil, refuse("Invalid task status %q.", s)
		}
	}
	tasks, _, err := c.listTasks(wsID, statuses)
	return tasks, err
}

type unreadableTask struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

func (c *Coordinator) listTasks(wsID string, statuses []string) ([]gateway.WorkstreamTask, []unreadableTask, error) {
	m := c.taskMutex(wsID)
	m.Lock()
	defer m.Unlock()

	root, err := c.checkedTasksDir(wsID, false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []gateway.WorkstreamTask{}, nil, nil
		}
		return nil, nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []gateway.WorkstreamTask{}, nil, nil
		}
		return nil, nil, err
	}
	var (
		out        []gateway.WorkstreamTask
		unreadable []unreadableTask
	)
	for _, e := range entries {
		// A link where a task's folder should be goes on to readTaskFile,
		// which says why it is no task.
		if strings.HasPrefix(e.Name(), ".") || (!e.IsDir() && e.Type()&os.ModeSymlink == 0) {
			continue
		}
		p := filepath.Join(root, e.Name(), taskFileName)
		rec, err := readTaskFile(p)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				unreadable = append(unreadable, unreadableTask{Path: filepath.ToSlash(filepath.Join(tasksDirName, e.Name(), taskFileName)), Reason: err.Error()})
			}
			continue
		}
		if len(statuses) > 0 && !slices.Contains(statuses, rec.Status) {
			continue
		}
		out = append(out, rec.toGateway())
	}
	slices.SortFunc(out, func(a, b gateway.WorkstreamTask) int {
		if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(taskSortNum(a.ID), taskSortNum(b.ID))
	})
	return out, unreadable, nil
}

func taskSortNum(id string) int {
	if m := taskNumRe.FindStringSubmatch(id); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	return 0
}

type taskUpdateInput struct {
	TaskID          string
	Title           *string
	Notes           *string
	Status          *string
	Stage           *string
	ClearStage      bool
	Fields          map[string]any
	AddLinks        []gateway.WorkstreamTaskLink
	RemoveLinks     []gateway.WorkstreamTaskLink
	ExpectedVersion *int
	By              string
}

func (c *Coordinator) updateTask(wsID string, in taskUpdateInput) (gateway.WorkstreamTask, error) {
	id, err := validateTaskID(in.TaskID)
	if err != nil {
		return gateway.WorkstreamTask{}, err
	}
	m := c.taskMutex(wsID)
	m.Lock()
	defer m.Unlock()

	root, err := c.checkedTasksDir(wsID, false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return gateway.WorkstreamTask{}, fmt.Errorf("task %s not found", id)
		}
		return gateway.WorkstreamTask{}, err
	}
	dir, err := checkedTaskDir(root, id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return gateway.WorkstreamTask{}, fmt.Errorf("task %s not found", id)
		}
		return gateway.WorkstreamTask{}, err
	}
	rec, err := readTaskFile(filepath.Join(dir, taskFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return gateway.WorkstreamTask{}, fmt.Errorf("task %s not found", id)
		}
		return gateway.WorkstreamTask{}, err
	}
	if in.ExpectedVersion != nil && rec.Version != *in.ExpectedVersion {
		return gateway.WorkstreamTask{}, &gateway.ConflictError{Code: "revision_conflict", Reason: fmt.Sprintf("task %s version is %d, expected %d", id, rec.Version, *in.ExpectedVersion)}
	}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" || utf8.RuneCountInString(t) > maxTaskTitle {
			return gateway.WorkstreamTask{}, fmt.Errorf("task title must be 1..%d characters", maxTaskTitle)
		}
		rec.Title = t
	}
	if in.Notes != nil {
		if utf8.RuneCountInString(*in.Notes) > maxTaskNotes {
			return gateway.WorkstreamTask{}, fmt.Errorf("task notes exceed %d characters", maxTaskNotes)
		}
		rec.Notes = *in.Notes
	}
	prevStatus, prevStage := rec.Status, rec.Stage
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if !validTaskStatus(st) {
			return gateway.WorkstreamTask{}, fmt.Errorf("invalid task status %q", st)
		}
		rec.Status = st
	}
	if in.ClearStage {
		rec.Stage = ""
	} else if in.Stage != nil {
		rec.Stage = strings.TrimSpace(*in.Stage)
	}
	if len(in.Fields) > 0 {
		merged := map[string]any{}
		for k, v := range rec.Fields {
			merged[k] = v
		}
		for k, v := range in.Fields {
			if v == nil {
				delete(merged, k)
			} else {
				merged[k] = v
			}
		}
		if err := validateTaskFields(merged); err != nil {
			return gateway.WorkstreamTask{}, err
		}
		if len(merged) == 0 {
			rec.Fields = nil
		} else {
			rec.Fields = merged
		}
	}
	if len(in.RemoveLinks) > 0 {
		rec.Links = removeTaskLinks(rec.Links, in.RemoveLinks)
	}
	if len(in.AddLinks) > 0 {
		validAdd, err := validateTaskLinks(in.AddLinks)
		if err != nil {
			return gateway.WorkstreamTask{}, err
		}
		rec.Links = mergeTaskLinks(rec.Links, validAdd)
	}
	now := c.now()
	if rec.Status != prevStatus || rec.Stage != prevStage {
		rec.StatusHistory = append(rec.StatusHistory, TaskStatusEntry{Status: rec.Status, Stage: rec.Stage, By: in.By, At: now})
		if len(rec.StatusHistory) > maxTaskStatusHistory {
			rec.StatusHistory = rec.StatusHistory[len(rec.StatusHistory)-maxTaskStatusHistory:]
		}
	}
	rec.Version++
	rec.UpdatedAt = now
	if err := writeTaskFile(dir, rec); err != nil {
		return gateway.WorkstreamTask{}, err
	}
	c.changed()
	return rec.toGateway(), nil
}

func (c *Coordinator) deleteTask(wsID, taskID string) error {
	id, err := validateTaskID(taskID)
	if err != nil {
		return err
	}
	m := c.taskMutex(wsID)
	m.Lock()
	defer m.Unlock()

	root, err := c.checkedTasksDir(wsID, false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("task %s not found", id)
		}
		return err
	}
	dir := filepath.Join(root, id)
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("task %s not found", id)
	}
	if err != nil {
		return err
	}
	if fi.IsDir() {
		// The record goes last, so a delete that fails part way leaves a
		// task read_task still finds.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Name() == taskFileName {
				continue
			}
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	c.changed()
	return nil
}

// maxHandOffLinks is how many of a task's links a hand-off shows.
const maxHandOffLinks = 10

// prepareTaskHandOff is the block that opens a message handing the task to
// an agent: its title, status, notes and links. An agent the task already
// links to, by any of the Sessions in recipient, has had that block, so it
// gets one line that names the task.
func (c *Coordinator) prepareTaskHandOff(wsID, taskID string, recipient ...string) (string, error) {
	t, err := c.readTask(wsID, taskID)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(t.Links, func(l gateway.WorkstreamTaskLink) bool {
		return l.Type == "session_id" && slices.Contains(recipient, l.Value)
	}) {
		return fmt.Sprintf("Task %s: %s (status: %s; use %s for its notes and links)", t.ID, t.Title, t.Status, ToolReadTask), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Task %s: %s\nStatus: %s", t.ID, t.Title, t.Status)
	if t.Stage != "" {
		fmt.Fprintf(&b, " (%s)", t.Stage)
	}
	b.WriteByte('\n')
	if t.Notes != "" {
		fmt.Fprintf(&b, "Notes:\n%s\n", clip(t.Notes, 1500))
	}
	if len(t.Links) > 0 {
		b.WriteString("Links:")
		for _, l := range t.Links[:min(len(t.Links), maxHandOffLinks)] {
			if l.Label != "" {
				fmt.Fprintf(&b, " [%s] %s (%s)", l.Type, l.Value, l.Label)
			} else {
				fmt.Fprintf(&b, " [%s] %s", l.Type, l.Value)
			}
		}
		if more := len(t.Links) - maxHandOffLinks; more > 0 {
			fmt.Fprintf(&b, " (and %d more; use %s for all of them)", more, ToolReadTask)
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String()), nil
}

func (c *Coordinator) recordTaskHandOff(wsID, taskID, sessionID string) {
	if taskID == "" || sessionID == "" {
		return
	}
	t, err := c.readTask(wsID, taskID)
	if err != nil {
		return
	}
	in := taskUpdateInput{
		TaskID:   t.ID,
		AddLinks: []gateway.WorkstreamTaskLink{{Type: "session_id", Value: sessionID}},
	}
	if t.Status == TaskTodo {
		st := TaskInProgress
		in.Status = &st
	}
	if _, err := c.updateTask(wsID, in); err != nil {
		c.cfg.Log("linking task " + t.ID + " to " + sessionID + ": " + err.Error())
	}
}
