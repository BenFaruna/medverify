package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/benfaruna/medverify/internal/llm"
	"github.com/benfaruna/medverify/internal/platform/auth"
	"github.com/benfaruna/medverify/internal/platform/httpx"
	"github.com/benfaruna/medverify/internal/scan"
)

const defaultMaxQuestionBody = 8 << 10

// HTTPHandler serves the per-scan question and transcript endpoints, plus the
// side-panel conversation list and archive/delete actions.
type HTTPHandler struct {
	service       *Service
	conversations *ConversationService
	logger        *slog.Logger
	maxBodyBytes  int64
}

// HTTPOptions configures the endpoints.
type HTTPOptions struct {
	Service       *Service
	Conversations *ConversationService
	Logger        *slog.Logger
	MaxBodyBytes  int64
}

// NewHTTPHandler builds the assistant endpoints.
func NewHTTPHandler(opts HTTPOptions) *HTTPHandler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	maxBody := opts.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxQuestionBody
	}
	return &HTTPHandler{
		service: opts.Service, conversations: opts.Conversations,
		logger: logger, maxBodyBytes: maxBody,
	}
}

type askRequest struct {
	Question string `json:"question"`
}

// Ask handles POST /v1/scans/{id}/questions.
func (h *HTTPHandler) Ask(w http.ResponseWriter, r *http.Request) {
	scanID, ok := h.scanID(w, r)
	if !ok {
		return
	}
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusUnauthorized, httpx.CodeUnauthorized, "A valid X-API-Key header is required."))
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, h.maxBodyBytes)
	var body askRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, h.maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusBadRequest, httpx.CodeBadRequest, "The body must be JSON with a question field."))
		return
	}
	if strings.TrimSpace(body.Question) == "" {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusBadRequest, httpx.CodeBadRequest, "A question is required."))
		return
	}

	answer, err := h.service.Ask(r.Context(), AskRequest{
		ScanID: scanID, ClientKey: principal.TenantKey(), Question: body.Question,
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

// Conversation handles GET /v1/scans/{id}/conversation.
func (h *HTTPHandler) Conversation(w http.ResponseWriter, r *http.Request) {
	scanID, ok := h.scanID(w, r)
	if !ok {
		return
	}
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusUnauthorized, httpx.CodeUnauthorized, "A valid X-API-Key header is required."))
		return
	}
	view, err := h.service.Conversation(r.Context(), scanID, principal.TenantKey())
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// ListConversations handles GET /v1/conversations. The `archived` query
// parameter selects the archived view; without it only active packs are listed.
func (h *HTTPHandler) ListConversations(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusUnauthorized, httpx.CodeUnauthorized, "A valid X-API-Key header is required."))
		return
	}
	archivedOnly, err := queryBool(r, "archived")
	if err != nil {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusBadRequest, httpx.CodeBadRequest, "The archived query parameter must be true or false."))
		return
	}
	if h.conversations == nil {
		h.writeConversationError(w, r, fmt.Errorf("assistant: conversation service is not configured"), "load")
		return
	}
	view, err := h.conversations.List(r.Context(), principal.TenantKey(), archivedOnly)
	if err != nil {
		h.writeConversationError(w, r, err, "load")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// UpdateConversation handles PATCH /v1/conversations/{id}. Today the only
// supported change is archived: true to move it to the archive, false to
// restore it.
func (h *HTTPHandler) UpdateConversation(w http.ResponseWriter, r *http.Request) {
	scanID, ok := h.scanID(w, r)
	if !ok {
		return
	}
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusUnauthorized, httpx.CodeUnauthorized, "A valid X-API-Key header is required."))
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, h.maxBodyBytes)
	var body struct {
		Archived *bool `json:"archived"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, h.maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || body.Archived == nil {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusBadRequest, httpx.CodeBadRequest, "The body must be JSON with an archived boolean."))
		return
	}
	if h.conversations == nil {
		h.writeConversationError(w, r, fmt.Errorf("assistant: conversation service is not configured"), "update")
		return
	}
	conversation, err := h.conversations.Archive(r.Context(), scanID, principal.TenantKey(), *body.Archived)
	if err != nil {
		h.writeConversationError(w, r, err, "update")
		return
	}
	writeJSON(w, http.StatusOK, conversation)
}

// DeleteConversation handles DELETE /v1/conversations/{id}. It erases the pack
// and its images immediately; archiving is the recoverable path.
func (h *HTTPHandler) DeleteConversation(w http.ResponseWriter, r *http.Request) {
	scanID, ok := h.scanID(w, r)
	if !ok {
		return
	}
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusUnauthorized, httpx.CodeUnauthorized, "A valid X-API-Key header is required."))
		return
	}
	if h.conversations == nil {
		h.writeConversationError(w, r, fmt.Errorf("assistant: conversation service is not configured"), "delete")
		return
	}
	if err := h.conversations.Delete(r.Context(), scanID, principal.TenantKey()); err != nil {
		h.writeConversationError(w, r, err, "delete")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func queryBool(r *http.Request, name string) (bool, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return false, nil
	}
	return strconv.ParseBool(raw)
}

func (h *HTTPHandler) writeConversationError(w http.ResponseWriter, r *http.Request, err error, action string) {
	if errors.Is(err, ErrConversationNotFound) {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusNotFound, httpx.CodeNotFound, "No conversation exists with this ID."))
		return
	}
	detail := map[string]string{
		"load":   "The conversations could not be loaded.",
		"update": "The conversation could not be updated.",
		"delete": "The conversation could not be deleted.",
	}[action]
	if detail == "" {
		detail = "The conversation request could not be completed."
	}
	// Never log a product name, preview, or any transcript text.
	h.logger.ErrorContext(r.Context(), "conversation request failed",
		slog.String("action", action), slog.Any("err", err))
	httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusInternalServerError, httpx.CodeInternalError, detail))
}

func (h *HTTPHandler) scanID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusBadRequest, httpx.CodeBadRequest, "The scan ID is not a valid UUID."))
		return uuid.Nil, false
	}
	return id, true
}

func (h *HTTPHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrQuestionEmpty):
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusBadRequest, httpx.CodeBadRequest, "A question is required."))
	case errors.Is(err, ErrQuestionTooLong):
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusUnprocessableEntity, httpx.CodeBadRequest, "The question is too long."))
	case errors.Is(err, scan.ErrScanNotFound):
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusNotFound, httpx.CodeNotFound, "No scan exists with this ID."))
	case errors.Is(err, ErrScanNotReady):
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusConflict, httpx.CodeConflict, "The scan has not finished and cannot answer questions yet."))
	case errors.Is(err, ErrTurnLimit):
		w.Header().Set("Retry-After", "3600")
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusTooManyRequests, httpx.CodeRateLimited, "This conversation has reached its turn limit."))
	case errors.Is(err, ErrConversationExpired), errors.Is(err, ErrConversationMissing):
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusGone, httpx.CodeNotFound, "This conversation is no longer available."))
	case llm.IsTransient(err):
		w.Header().Set("Retry-After", "5")
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusServiceUnavailable, httpx.CodeUnavailable, "The assistant is temporarily unavailable. Please retry."))
	default:
		// Never log the question or any model text.
		h.logger.ErrorContext(r.Context(), "assistant request failed", slog.Any("err", err))
		httpx.WriteProblem(w, r, httpx.NewProblem(http.StatusInternalServerError, httpx.CodeInternalError, "The question could not be answered."))
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
