package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/tasks"
)

// taskRoutes serves monitoring and lifecycle routes. Creation and edits stay
// in Agent chat.
type taskRoutes struct {
	service *tasks.Service
	auth    *auth.Service
	origins *http.CrossOriginProtection
}

type taskListItem struct {
	tasks.TaskSummary
	CreatedBy string `json:"created_by"`
}

type taskDetail struct {
	tasks.TaskDetail
	CreatedBy string `json:"created_by"`
}

func mountTasks(r chi.Router, service *tasks.Service, users *auth.Service) {
	routes := &taskRoutes{service: service, auth: users, origins: http.NewCrossOriginProtection()}
	r.Group(func(r chi.Router) {
		r.Use(routes.available)
		r.Get("/tasks", routes.list)
		r.Get("/tasks/problems", routes.problems)
		r.Get("/tasks/{id}", routes.get)
		r.Get("/tasks/{id}/runs", routes.runs)
		r.Get("/tasks/{id}/revisions", routes.revisions)
		r.Get("/tasks/{id}/dry-run", routes.dryRun)
		r.Get("/runs/{id}", routes.run)
		r.Get("/task-templates", routes.templates)
		r.Get("/task-templates/{id}", routes.template)
		r.Group(func(r chi.Router) {
			r.Use(routes.origins.Handler)
			r.Post("/tasks/problems/acknowledge", routes.acknowledge)
			r.Post("/tasks/{id}/pause", routes.lifecycle((*tasks.Service).Pause))
			r.Post("/tasks/{id}/resume", routes.lifecycle((*tasks.Service).Resume))
			r.Post("/tasks/{id}/cancel", routes.lifecycle((*tasks.Service).Cancel))
		})
	})
}

func (t *taskRoutes) available(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if t.service == nil {
			respondError(w, http.StatusServiceUnavailable, "The task runtime is not running.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authors returns a function that names who created a task or revision:
// "you", another user's display name, or "someone else" for an account that
// is gone or a task from before sign-in.
func (t *taskRoutes) authors(r *http.Request) func(owner string) string {
	viewer, _ := auth.UserFrom(r.Context())
	var names map[string]string
	if t.auth != nil {
		names, _ = t.auth.DisplayNames(r.Context())
	}
	return func(owner string) string {
		switch {
		case owner != "" && owner == viewer.ID:
			return "you"
		case names[owner] != "":
			return names[owner]
		default:
			return "someone else"
		}
	}
}

func (t *taskRoutes) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("limit"))
	list, more, err := t.service.List(r.Context(), tasks.TaskFilter{
		State: query.Get("state"), Problems: query.Get("problems") == "1", Before: query.Get("before"), Limit: limit,
	})
	if err != nil {
		respondError(w, http.StatusInternalServerError, "Could not list tasks.")
		return
	}
	items := make([]taskListItem, 0, len(list))
	createdBy := t.authors(r)
	for _, task := range list {
		items = append(items, taskListItem{TaskSummary: task, CreatedBy: createdBy(task.OwnerID)})
	}
	respondJSON(w, http.StatusOK, map[string]any{"tasks": items, "more": more})
}

func (t *taskRoutes) get(w http.ResponseWriter, r *http.Request) {
	detail, err := t.service.Get(r.Context(), chi.URLParam(r, "id"), 100)
	if err != nil {
		taskError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, taskDetail{TaskDetail: detail, CreatedBy: t.authors(r)(detail.OwnerID)})
}

func (t *taskRoutes) runs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	detail, err := t.service.Get(r.Context(), chi.URLParam(r, "id"), limit)
	if err != nil {
		taskError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"occurrences": detail.Occurrences})
}

type revisionItem struct {
	tasks.RevisionView
	CreatedBy string `json:"created_by"`
}

func (t *taskRoutes) revisions(w http.ResponseWriter, r *http.Request) {
	views, err := t.service.Revisions(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		taskError(w, err)
		return
	}
	items := make([]revisionItem, 0, len(views))
	createdBy := t.authors(r)
	for _, view := range views {
		items = append(items, revisionItem{RevisionView: view, CreatedBy: createdBy(view.OwnerID)})
	}
	respondJSON(w, http.StatusOK, map[string]any{"revisions": items})
}

// dryRun reports what a run would do now. It reads the state cache and calls
// no service, so it is a GET.
func (t *taskRoutes) dryRun(w http.ResponseWriter, r *http.Request) {
	result, err := t.service.TaskDryRun(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("trigger"))
	if err != nil {
		taskError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, result)
}

func (t *taskRoutes) templates(w http.ResponseWriter, r *http.Request) {
	templates, err := t.service.Templates(r.Context())
	if err != nil {
		taskError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"templates": templates})
}

func (t *taskRoutes) template(w http.ResponseWriter, r *http.Request) {
	version, _ := strconv.Atoi(r.URL.Query().Get("version"))
	template, err := t.service.Template(r.Context(), chi.URLParam(r, "id"), version)
	if errors.Is(err, tasks.ErrTemplateNotFound) {
		respondError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		taskError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, template)
}

func (t *taskRoutes) run(w http.ResponseWriter, r *http.Request) {
	detail, err := t.service.Run(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		taskError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, detail)
}

func (t *taskRoutes) problems(w http.ResponseWriter, r *http.Request) {
	count, err := t.service.Problems(r.Context())
	if err != nil {
		respondError(w, http.StatusInternalServerError, "Could not count task problems.")
		return
	}
	respondJSON(w, http.StatusOK, count)
}

func (t *taskRoutes) acknowledge(w http.ResponseWriter, r *http.Request) {
	if err := t.service.AcknowledgeProblems(r.Context()); err != nil {
		respondError(w, http.StatusInternalServerError, "Could not acknowledge task problems.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (t *taskRoutes) lifecycle(operation func(*tasks.Service, context.Context, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if err := operation(t.service, r.Context(), id); err != nil {
			taskError(w, err)
			return
		}
		detail, err := t.service.Get(r.Context(), id, 100)
		if err != nil {
			taskError(w, err)
			return
		}
		respondJSON(w, http.StatusOK, taskDetail{TaskDetail: detail, CreatedBy: t.authors(r)(detail.OwnerID)})
	}
}

func taskError(w http.ResponseWriter, err error) {
	var validation *tasks.ValidationError
	switch {
	case errors.Is(err, tasks.ErrNotFound):
		respondError(w, http.StatusNotFound, "No task or run has that ID.")
	case errors.Is(err, tasks.ErrTaskState):
		respondError(w, http.StatusConflict, "The task's current state does not allow that.")
	case errors.As(err, &validation):
		respondError(w, http.StatusConflict, "The task still does not validate: "+validation.Error())
	default:
		respondError(w, http.StatusInternalServerError, "The task operation failed.")
	}
}

func respondError(w http.ResponseWriter, status int, message string) {
	respondJSON(w, status, map[string]string{"error": message})
}
