package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// notifyLookup bounds how long authoring waits for Home Assistant's service
// list.
const notifyLookup = 3 * time.Second

// notifyServices lists Home Assistant's notify services, or reports that the
// adapter cannot list them.
func (s *Service) notifyServices(ctx context.Context) ([]string, bool) {
	lister, ok := s.opts.Home.(ServiceLister)
	if !ok {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, notifyLookup)
	defer cancel()
	services, err := lister.Services(ctx)
	if err != nil {
		return nil, false
	}
	names := make([]string, 0, len(services["notify"]))
	for _, name := range services["notify"] {
		names = append(names, "notify."+name)
	}
	return names, true
}

// allowedNotifyServices lists the notify services a task may use now.
func (s *Service) allowedNotifyServices(ctx context.Context) []string {
	names, _ := s.notifyServices(ctx)
	allowed := make([]string, 0, len(names))
	for _, name := range names {
		if s.opts.Allow.NotificationAllowed(name) {
			allowed = append(allowed, name)
		}
	}
	return allowed
}

// checkNotify reports an on_problem service Home Assistant does not offer.
// When the service list is unavailable it warns instead.
func (s *Service) checkNotify(ctx context.Context, definition Definition, issues []Issue, warnings []string) ([]Issue, []string) {
	notice := definition.OnProblem
	if notice == nil || !s.opts.Allow.NotificationAllowed(notice.Service) {
		return issues, warnings
	}
	names, ok := s.notifyServices(ctx)
	switch {
	case !ok:
		warnings = append(warnings, "Home Assistant's services could not be listed, so "+notice.Service+" was not checked.")
	case !slices.Contains(names, notice.Service):
		message := notice.Service + " is not a Home Assistant notify service"
		if allowed := s.allowedNotifyServices(ctx); len(allowed) > 0 {
			message += "; available: " + strings.Join(allowed, ", ")
		}
		issues = append(issues, Issue{Path: "on_problem.service", Message: message})
	}
	return issues, warnings
}

// TemplateRequest instantiates a template for a preview.
type TemplateRequest struct {
	ID string
	// Version selects a version; 0 means the latest.
	Version    int
	Parameters map[string]any
	// TaskID previews the result as the next revision of a task.
	TaskID string
	Draft  bool
}

// PreviewTemplate instantiates a template and previews the definition it
// produces. The preview token carries the template provenance, so the task or
// revision it creates records the template version and parameter values.
func (s *Service) PreviewTemplate(ctx context.Context, request TemplateRequest, sessionID string) PreviewResult {
	template, err := s.opts.Store.Template(ctx, request.ID, request.Version)
	if err != nil {
		return PreviewResult{Errors: []Issue{{Path: "template.id", Message: err.Error()}}}
	}
	raw, values, err := template.Instantiate(request.Parameters)
	if err != nil {
		issues := asIssues(err)
		for i := range issues {
			if !strings.HasPrefix(issues[i].Path, "parameters.") {
				issues[i].Path = "template definition." + issues[i].Path
			}
		}
		return PreviewResult{Errors: issues}
	}
	use := &TemplateUse{ID: template.ID, Version: template.Version, Parameters: values}
	var result PreviewResult
	if request.TaskID != "" {
		result = s.PreviewRevision(ctx, request.TaskID, raw, sessionID)
	} else {
		result = s.Preview(ctx, raw, sessionID, request.Draft)
	}
	result.Template = use
	if result.PreviewToken != "" {
		s.mu.Lock()
		if entry, ok := s.previews[result.PreviewToken]; ok {
			entry.template = use
			s.previews[result.PreviewToken] = entry
		}
		s.mu.Unlock()
	}
	return result
}

// SaveTemplateRequest stores a template version from the agent or API.
type SaveTemplateRequest struct {
	Template        Template
	ExpectedVersion int
	OwnerID         string
	SessionID       string
	OperationKey    string
}

// SaveTemplate validates and stores the next version of a template.
func (s *Service) SaveTemplate(ctx context.Context, request SaveTemplateRequest) (Template, error) {
	saved, err := s.opts.Store.SaveTemplate(ctx, TemplateSave(request), s.now())
	var field *FieldError
	if errors.As(err, &field) {
		return Template{}, &ValidationError{Issues: asIssues(err)}
	}
	return saved, err
}

func (s *Service) Templates(ctx context.Context) ([]Template, error) {
	return s.opts.Store.Templates(ctx)
}

func (s *Service) Template(ctx context.Context, id string, version int) (Template, error) {
	return s.opts.Store.Template(ctx, id, version)
}

// RevisionTemplate returns the template a revision was instantiated from.
func (s *Store) RevisionTemplate(ctx context.Context, taskID string, revision int) (*TemplateUse, error) {
	var id, parameters sql.NullString
	var version sql.NullInt64
	err := s.reader.QueryRowContext(ctx, `
		SELECT template_id, template_version, template_parameters FROM task_revisions WHERE task_id = ? AND revision = ?`,
		taskID, revision).Scan(&id, &version, &parameters)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return scanTemplateUse(id, parameters, version), nil
}

// MarshalJSON keeps a template body readable as a JSON object.
func (t Template) MarshalJSON() ([]byte, error) {
	type plain Template
	if !json.Valid(t.Body) {
		t.Body = json.RawMessage("null")
	}
	return json.Marshal(plain(t))
}
