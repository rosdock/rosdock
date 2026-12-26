package agents

import (
	"context"
	"errors"
	"strings"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/server/repo"
)

// Templates of a new stack (6.6, D-189): folders _templates/<name>/ of the repository, read
// only. None come with rosdock; they are written by Git. Like the archive, the folder is no
// host, as agent names never start with "_".

// TemplatesDir is the folder of the repository with the templates.
const TemplatesDir = "_templates"

// ErrTemplateNotFound: the repository has no template of that name.
var ErrTemplateNotFound = errors.New("agents: no such template")

// maxTemplates bounds the templates listed.
const maxTemplates = 500

// Template is one template.
type Template struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
}

// TemplateList is the templates at the head of the repository, by name.
type TemplateList struct {
	Commit    string     `json:"commit,omitempty"`
	Items     []Template `json:"items"`
	Truncated bool       `json:"truncated,omitzero"`
}

// Templates lists the templates. A folder whose name is no stack name is left out.
func (r *Registry) Templates(ctx context.Context) (*TemplateList, error) {
	if !r.canDeploy() {
		return nil, ErrNoRepository
	}
	out := &TemplateList{Items: []Template{}}
	head := r.o.Repo.Head()
	if head == nil {
		return out, nil
	}
	out.Commit = head.Commit
	list, err := head.List(ctx, TemplatesDir)
	if err != nil {
		return nil, err
	}
	// The files of all templates in one read, counted by their folder.
	files, err := head.Tree(ctx, TemplatesDir)
	if err != nil {
		return nil, err
	}
	count := map[string]int{}
	for _, f := range files {
		if name, _, ok := strings.Cut(strings.TrimPrefix(f.Path, TemplatesDir+"/"), "/"); ok {
			count[name]++
		}
	}
	for _, e := range list {
		name := strings.TrimPrefix(e.Path, TemplatesDir+"/")
		if e.Type != "tree" || names.Stack(name) != nil {
			continue
		}
		if len(out.Items) == maxTemplates {
			out.Truncated = true
			break
		}
		out.Items = append(out.Items, Template{Name: name, Files: count[name]})
	}
	return out, nil
}

// templateOf checks the name of a template and returns the head and its folder.
func (r *Registry) templateOf(ctx context.Context, name string) (*repo.Snapshot, string, error) {
	if names.Stack(name) != nil {
		return nil, "", &InvalidError{Msg: "name: not a valid name"}
	}
	if !r.canDeploy() {
		return nil, "", ErrNoRepository
	}
	head := r.o.Repo.Head()
	if head == nil {
		return nil, "", ErrTemplateNotFound
	}
	dir := TemplatesDir + "/" + name
	files, err := head.Tree(ctx, dir)
	if err != nil {
		return nil, "", err
	}
	if len(files) == 0 {
		return nil, "", ErrTemplateNotFound
	}
	return head, dir, nil
}

// TemplateFiles lists the files of a template, as ArchiveFiles does for an entry.
func (r *Registry) TemplateFiles(ctx context.Context, name string) (*StackFiles, error) {
	head, dir, err := r.templateOf(ctx, name)
	if err != nil {
		return nil, err
	}
	return filesAt(ctx, head, dir)
}

// TemplateFile reads one file of a template, with the refusals of EditorFile.
func (r *Registry) TemplateFile(ctx context.Context, name, rel string) (*FileContent, error) {
	head, dir, err := r.templateOf(ctx, name)
	if err != nil {
		return nil, err
	}
	return fileAt(ctx, head, dir, rel)
}
