package tasks

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/commitmsg"
	"github.com/rosdock/rosdock/internal/server/repo"
)

// Errors of the changes.
var (
	ErrNotFound = errors.New("no such task")
	// ErrConflict: the file changed since the UI read it; nothing was written.
	ErrConflict = errors.New("the task changed in the meantime")
	ErrTooMany  = fmt.Errorf("at most %d tasks", MaxTasks)
	// ErrNoRepeat: the next task is asked for a task that does not repeat or is open.
	ErrNoRepeat = errors.New("the task does not repeat or is not done")
)

// InvalidError is a change the rules do not allow; Msg names the field, in English.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(err error) error {
	if err == nil {
		return nil
	}
	return &InvalidError{Msg: err.Error()}
}

// changeTimeout bounds a change, which goes on when the browser leaves.
const changeTimeout = 2 * time.Minute

// Options of the service.
type Options struct {
	Repo  *repo.Repo
	Audit *audit.Log
	Msgs  *commitmsg.Messages
	Zone  *time.Location // the server's time zone: a task is overdue after its day there
	Now   func() time.Time
	Log   *slog.Logger
}

// Service reads the tasks from the head of the repository and writes changes as commits.
type Service struct {
	o     Options
	mu    sync.Mutex
	cache *List
}

// New returns the service.
func New(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Zone == nil {
		o.Zone = time.UTC
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Service{o: o}
}

// Problem is a file in _tasks/ that is no valid task.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"` // English
}

// List is every task of a commit. Tasks have no text; Get has it.
type List struct {
	Commit   string    `json:"-"`
	Tasks    []*Task   `json:"tasks"`
	Problems []Problem `json:"problems"`
	// Today is the day in the server's time zone; a task is overdue when its due date lies
	// before it.
	Today string `json:"today"`
	byID  map[string]*Task
}

// Today returns the day in the server's time zone.
func (s *Service) Today() time.Time {
	n := s.o.Now().In(s.o.Zone)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// List returns the tasks of the head, read again only when the head changed.
func (s *Service) List(ctx context.Context) (*List, error) {
	snap := s.o.Repo.Head()
	commit := ""
	if snap != nil {
		commit = snap.Commit
	}
	s.mu.Lock()
	c := s.cache
	s.mu.Unlock()
	if c == nil || c.Commit != commit {
		var err error
		if c, err = read(ctx, snap); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.cache = c
		s.mu.Unlock()
	}
	out := *c
	out.Today = s.Today().Format(time.DateOnly)
	return &out, nil
}

// Get returns one task with its text.
func (s *Service) Get(ctx context.Context, id string) (*Task, error) {
	l, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	t, ok := l.byID[id]
	if !ok {
		return nil, ErrNotFound
	}
	return t, nil
}

// All returns every task with its text, in the order of the ids, for the export.
func (s *Service) All(ctx context.Context) ([]*Task, error) {
	l, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*Task, 0, len(l.Tasks))
	for _, t := range l.Tasks {
		out = append(out, l.byID[t.ID])
	}
	return out, nil
}

// read reads the tasks of snap.
func read(ctx context.Context, snap *repo.Snapshot) (*List, error) {
	l := &List{Tasks: []*Task{}, Problems: []Problem{}, byID: map[string]*Task{}}
	if snap == nil {
		return l, nil
	}
	l.Commit = snap.Commit
	// Not more than the limit is read, and no file above its size: whoever can write to the
	// remote cannot make every reading of the list take much memory.
	seen, over := 0, false
	files, problems, err := snap.ReadFilesUpTo(ctx, func(p string) bool {
		if _, ok := IDOf(p); !ok {
			return false
		}
		if seen++; seen > MaxTasks {
			over = true
			return false
		}
		return true
	}, MaxFileBytes)
	if err != nil {
		return nil, err
	}
	if over {
		l.Problems = append(l.Problems, Problem{Path: Dir + "/", Message: fmt.Sprintf("more than %d task files; the files after the first %d by name are not read", MaxTasks, MaxTasks)})
	}
	for p, err := range problems {
		l.Problems = append(l.Problems, Problem{Path: p, Message: problemText(err)})
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		id, _ := IDOf(p)
		switch {
		case !ValidID(id):
			l.Problems = append(l.Problems, Problem{Path: p, Message: "the name is not an id: lower-case letters, digits and -, at most 64 characters"})
			continue
		}
		t, err := Parse(id, files[p])
		if err != nil {
			l.Problems = append(l.Problems, Problem{Path: p, Message: err.Error()})
			continue
		}
		l.byID[id] = t
		short := *t
		short.Body = ""
		if done, total := CountBoxes(t.Body); total > 0 {
			short.Steps = &Steps{Done: done, Total: total}
		}
		l.Tasks = append(l.Tasks, &short)
	}
	sort.Slice(l.Problems, func(i, j int) bool { return l.Problems[i].Path < l.Problems[j].Path })
	return l, nil
}

func problemText(err error) string {
	switch {
	case errors.Is(err, repo.ErrTooLarge):
		return fmt.Sprintf("the file is larger than %d KB", MaxFileBytes>>10)
	case errors.Is(err, repo.ErrNotRegular):
		return "not a regular file"
	}
	return "the file cannot be read"
}

// change commits one change of task files. build gets the current file of a task (nil if
// there is none) and returns what to write.
func (s *Service) change(ctx context.Context, action, actor string,
	build func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error)) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), changeTimeout)
	defer cancel()
	_, err := s.o.Repo.Commit(ctx, repo.Change{Action: action, Author: actor, Trigger: actor, Build: build})
	return err
}

// current reads the file of task id at head and checks that it is the version the UI saw.
func current(ctx context.Context, head *repo.Snapshot, id, version string) (*Task, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	b, err := head.ReadFile(ctx, PathOf(id))
	if errors.Is(err, repo.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if VersionOf(b) != version {
		return nil, ErrConflict
	}
	t, err := Parse(id, b)
	if err != nil {
		return nil, invalid(err)
	}
	return t, nil
}

// newID draws an id that head does not use yet.
func newID(ctx context.Context, head *repo.Snapshot, taken map[string]bool) (string, error) {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	for range 20 {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		for i := range b {
			b[i] = letters[int(b[i])%len(letters)]
		}
		id := string(b)
		if taken[id] {
			continue
		}
		if _, err := head.ReadFile(ctx, PathOf(id)); errors.Is(err, repo.ErrNotFound) {
			return id, nil
		}
	}
	return "", errors.New("no free id")
}

// count returns the number of task files at head.
func count(ctx context.Context, head *repo.Snapshot) (int, error) {
	if head == nil {
		return 0, nil
	}
	entries, err := head.List(ctx, Dir)
	if errors.Is(err, repo.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if _, ok := IDOf(e.Path); ok {
			n++
		}
	}
	return n, nil
}

func (s *Service) stamp(actor string) Stamp {
	return Stamp{At: s.o.Now().UTC().Truncate(time.Second), By: actor}
}

func (s *Service) record(ctx context.Context, code, actor string, params map[string]string) {
	if s.o.Audit == nil {
		return
	}
	if err := s.o.Audit.Record(context.WithoutCancel(ctx), audit.Entry{Level: audit.Info, Code: code, Actor: actor, Result: audit.OK, Params: params}); err != nil {
		s.o.Log.Error("an audit entry of a task could not be written", "code", code, "err", err)
	}
}

func (s *Service) msg(key, title string) string {
	return s.o.Msgs.Must(key, map[string]string{"title": title})
}

func write(e *repo.Edit, t *Task) error {
	b, err := Format(t)
	if err != nil {
		return invalid(err)
	}
	if e.Write == nil {
		e.Write = map[string]repo.File{}
	}
	e.Write[PathOf(t.ID)] = repo.File{Data: b}
	return nil
}

// From says where a new task comes from, for the audit log.
const (
	FromUI      = "ui"
	FromFinding = "finding"
	FromRepeat  = "repeat"
)

// Create adds an open task and returns its id.
func (s *Service) Create(ctx context.Context, f Fields, body, from, actor string) (string, error) {
	if err := f.Check(); err != nil {
		return "", invalid(err)
	}
	if err := checkBody(body); err != nil {
		return "", err
	}
	if from != FromFinding {
		from = FromUI
	}
	var id string
	err := s.change(ctx, "task-create", actor, func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
		n, err := count(ctx, head)
		if err != nil {
			return repo.Edit{}, err
		}
		if n >= MaxTasks {
			return repo.Edit{}, ErrTooMany
		}
		if id, err = newID(ctx, head, nil); err != nil {
			return repo.Edit{}, err
		}
		t := &Task{ID: id, Fields: f, Status: StatusOpen, Created: s.stamp(actor), Body: body}
		e := repo.Edit{Subject: s.msg("commit.task.created", f.Title)}
		return e, write(&e, t)
	})
	if err != nil {
		return "", err
	}
	s.record(ctx, audit.TaskCreated, actor, map[string]string{"task": id, "title": f.Title, "from": from})
	return id, nil
}

func checkBody(body string) error {
	if len(body) > MaxBodyBytes {
		return invalid(fmt.Errorf("text: at most %d KB", MaxBodyBytes>>10))
	}
	if strings.ContainsRune(body, 0) {
		return invalid(errors.New("text: no NUL characters"))
	}
	return nil
}

// Update replaces the fields and the text of a task.
func (s *Service) Update(ctx context.Context, id, version string, f Fields, body, actor string) error {
	if err := f.Check(); err != nil {
		return invalid(err)
	}
	if err := checkBody(body); err != nil {
		return err
	}
	err := s.change(ctx, "task-change", actor, func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
		t, err := current(ctx, head, id, version)
		if err != nil {
			return repo.Edit{}, err
		}
		t.Fields, t.Body = f, body
		e := repo.Edit{Subject: s.msg("commit.task.changed", f.Title)}
		return e, write(&e, t)
	})
	if errors.Is(err, repo.ErrNoChange) {
		return nil
	}
	if err != nil {
		return err
	}
	s.record(ctx, audit.TaskChanged, actor, map[string]string{"task": id, "title": f.Title, "what": "fields"})
	return nil
}

// SetDone marks a task done or open again. Done in the UI, a repeating task gets its next
// one in the same commit, and loses its repeat (D-160). It returns the id of the next task.
func (s *Service) SetDone(ctx context.Context, id, version string, done bool, actor string) (string, error) {
	var next, title string
	err := s.change(ctx, "task-done", actor, func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
		next = ""
		t, err := current(ctx, head, id, version)
		if err != nil {
			return repo.Edit{}, err
		}
		title = t.Title
		if (t.Status == StatusDone) == done {
			return repo.Edit{}, repo.ErrNoChange
		}
		e := repo.Edit{Subject: s.msg("commit.task.reopened", t.Title)}
		if !done {
			t.Status, t.Done = StatusOpen, nil
			return e, write(&e, t)
		}
		e.Subject = s.msg("commit.task.done", t.Title)
		st := s.stamp(actor)
		t.Status, t.Done = StatusDone, &st
		if t.Repeat != "" {
			n, err := s.nextOf(ctx, head, t, actor)
			if err != nil {
				return repo.Edit{}, err
			}
			next = n.ID
			if err := write(&e, n); err != nil {
				return repo.Edit{}, err
			}
			t.Repeat = ""
		}
		return e, write(&e, t)
	})
	if errors.Is(err, repo.ErrNoChange) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if done {
		s.record(ctx, audit.TaskDone, actor, map[string]string{"task": id, "title": title, "next": next})
		if next != "" {
			s.record(ctx, audit.TaskCreated, actor, map[string]string{"task": next, "title": title, "from": FromRepeat})
		}
	} else {
		s.record(ctx, audit.TaskReopened, actor, map[string]string{"task": id, "title": title})
	}
	return next, nil
}

// nextOf builds the next task of a repeating one.
func (s *Service) nextOf(ctx context.Context, head *repo.Snapshot, t *Task, actor string) (*Task, error) {
	n, err := count(ctx, head)
	if err != nil {
		return nil, err
	}
	if n >= MaxTasks {
		return nil, ErrTooMany
	}
	due, err := NextDue(t.Due, t.Repeat, s.Today())
	if err != nil {
		return nil, invalid(err)
	}
	id, err := newID(ctx, head, map[string]bool{t.ID: true})
	if err != nil {
		return nil, err
	}
	f := t.Fields
	f.Due = due
	f.Tags = append([]string(nil), t.Tags...)
	f.Links = append([]Link(nil), t.Links...)
	return &Task{ID: id, Fields: f, Status: StatusOpen, Created: s.stamp(actor), Body: ClearBoxes(t.Body)}, nil
}

// Next adds the next task of a repeating task that was marked done outside the UI (in the
// editor or the remote), where rosdock adds none (D-160).
func (s *Service) Next(ctx context.Context, id, version, actor string) (string, error) {
	var next, title string
	err := s.change(ctx, "task-next", actor, func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
		t, err := current(ctx, head, id, version)
		if err != nil {
			return repo.Edit{}, err
		}
		if t.Status != StatusDone || t.Repeat == "" {
			return repo.Edit{}, ErrNoRepeat
		}
		title = t.Title
		n, err := s.nextOf(ctx, head, t, actor)
		if err != nil {
			return repo.Edit{}, err
		}
		next = n.ID
		t.Repeat = ""
		e := repo.Edit{Subject: s.msg("commit.task.next", t.Title)}
		if err := write(&e, n); err != nil {
			return repo.Edit{}, err
		}
		return e, write(&e, t)
	})
	if err != nil {
		return "", err
	}
	s.record(ctx, audit.TaskCreated, actor, map[string]string{"task": next, "title": title, "from": FromRepeat})
	return next, nil
}

// Check sets a check box of the text (D-160): line counts in the text below the head, want
// is the state the UI showed.
func (s *Service) Check(ctx context.Context, id, version string, line int, want, checked bool, actor string) error {
	var title string
	err := s.change(ctx, "task-check", actor, func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
		t, err := current(ctx, head, id, version)
		if err != nil {
			return repo.Edit{}, err
		}
		title = t.Title
		if t.Body, err = SetBox(t.Body, line, want, checked); err != nil {
			return repo.Edit{}, ErrConflict
		}
		key := "commit.task.checked"
		if !checked {
			key = "commit.task.unchecked"
		}
		e := repo.Edit{Subject: s.msg(key, t.Title)}
		return e, write(&e, t)
	})
	if errors.Is(err, repo.ErrNoChange) {
		return nil
	}
	if err != nil {
		return err
	}
	s.record(ctx, audit.TaskChanged, actor, map[string]string{"task": id, "title": title, "what": "check"})
	return nil
}

// Delete removes a task.
func (s *Service) Delete(ctx context.Context, id, version, actor string) error {
	var title string
	err := s.change(ctx, "task-delete", actor, func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
		t, err := current(ctx, head, id, version)
		if err != nil {
			return repo.Edit{}, err
		}
		title = t.Title
		return repo.Edit{Subject: s.msg("commit.task.deleted", t.Title), Delete: []string{PathOf(id)}}, nil
	})
	if err != nil {
		return err
	}
	s.record(ctx, audit.TaskDeleted, actor, map[string]string{"task": id, "title": title})
	return nil
}
