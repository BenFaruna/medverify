package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// ErrConversationNotFound means no pack conversation exists for this tenant.
// It is reported as 404 so an id from another tenant is indistinguishable from
// an id that never existed.
var ErrConversationNotFound = errors.New("conversation not found")

// ConversationSummary is one pack in the side panel. A conversation is a scan:
// its ID is the scan ID used by the result and transcript endpoints.
type ConversationSummary struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Preview    string     `json:"preview,omitempty"`
	Status     string     `json:"status"`
	Verdict    string     `json:"verdict,omitempty"`
	Language   string     `json:"language"`
	Archived   bool       `json:"archived"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	LastTurnAt *time.Time `json:"last_turn_at,omitempty"`
}

// ConversationList is the side panel response. The data is user text (a
// product name and a question preview), so callers must never cache it.
type ConversationList struct {
	Conversations []ConversationSummary `json:"conversations"`
}

// ConversationStore reads and archives scan-centric conversations. Every method
// takes the tenant key; a conversation owned by another client is reported as
// not found rather than found-and-forbidden.
type ConversationStore interface {
	ListConversations(ctx context.Context, clientKey string, archivedOnly bool, limit int) ([]ConversationSummary, error)
	GetConversationSummary(ctx context.Context, scanID uuid.UUID, clientKey string) (ConversationSummary, bool, error)
	SetConversationArchived(ctx context.Context, scanID uuid.UUID, clientKey string, archived bool) (ConversationSummary, bool, error)
}

// ScanEraser deletes a scan and its image objects. It is implemented outside
// this package so the assistant never owns storage deletion order.
type ScanEraser interface {
	Erase(ctx context.Context, scanID uuid.UUID) error
}

// ConversationServiceOptions configures the side-panel service.
type ConversationServiceOptions struct {
	Store  ConversationStore
	Eraser ScanEraser
	Logger *slog.Logger
	// Limit bounds one list. Zero selects 100; values above 200 are capped.
	Limit int
}

// ConversationService lists, archives, and deletes pack conversations.
type ConversationService struct {
	store  ConversationStore
	eraser ScanEraser
	logger *slog.Logger
	limit  int
}

// NewConversationService builds the side-panel service.
func NewConversationService(opts ConversationServiceOptions) (*ConversationService, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("assistant: a conversation store is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	return &ConversationService{store: opts.Store, eraser: opts.Eraser, logger: logger, limit: limit}, nil
}

// List returns active conversations by default, or the archived ones when
// archivedOnly is set. It never returns another tenant's packs.
func (s *ConversationService) List(ctx context.Context, clientKey string, archivedOnly bool) (ConversationList, error) {
	conversations, err := s.store.ListConversations(ctx, clientKey, archivedOnly, s.limit)
	if err != nil {
		return ConversationList{}, err
	}
	if conversations == nil {
		conversations = []ConversationSummary{}
	}
	return ConversationList{Conversations: conversations}, nil
}

// Archive marks a conversation for deletion, or restores it when archived is
// false. A missing conversation is ErrConversationNotFound.
func (s *ConversationService) Archive(ctx context.Context, scanID uuid.UUID, clientKey string, archived bool) (ConversationSummary, error) {
	conversation, found, err := s.store.SetConversationArchived(ctx, scanID, clientKey, archived)
	if err != nil {
		return ConversationSummary{}, err
	}
	if !found {
		return ConversationSummary{}, ErrConversationNotFound
	}
	s.logger.InfoContext(ctx, "conversation archive changed",
		slog.String("scan_id", scanID.String()),
		slog.Bool("archived", archived),
	)
	return conversation, nil
}

// Delete erases one conversation immediately. The tenant check happens before
// any object is touched: the eraser has no tenant scope of its own.
func (s *ConversationService) Delete(ctx context.Context, scanID uuid.UUID, clientKey string) error {
	if _, found, err := s.store.GetConversationSummary(ctx, scanID, clientKey); err != nil {
		return err
	} else if !found {
		return ErrConversationNotFound
	}
	if s.eraser == nil {
		return fmt.Errorf("assistant: conversation deletion is not configured")
	}
	if err := s.eraser.Erase(ctx, scanID); err != nil {
		return fmt.Errorf("assistant: erase conversation: %w", err)
	}
	s.logger.InfoContext(ctx, "conversation deleted", slog.String("scan_id", scanID.String()))
	return nil
}

func conversationSummaryFromRow(row conversationSummaryRow) ConversationSummary {
	summary := ConversationSummary{
		ID:        row.ScanID.String(),
		Title:     productNameFromExtracted(row.Extracted),
		Preview:   row.Preview,
		Status:    row.Status,
		Verdict:   row.VerdictCode,
		Language:  row.Language,
		Archived:  row.ArchivedAt != nil,
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
	if row.ArchivedAt != nil {
		archivedAt := *row.ArchivedAt
		summary.ArchivedAt = &archivedAt
	}
	// last_turn_at is coalesced to created_at, so it is only worth showing when
	// a transcript turn actually exists.
	if row.LastTurnAt.After(row.CreatedAt) {
		lastTurn := row.LastTurnAt
		summary.LastTurnAt = &lastTurn
	}
	return summary
}

func productNameFromExtracted(extracted []byte) string {
	if len(extracted) == 0 {
		return ""
	}
	var label struct {
		ProductName struct {
			Value *string `json:"value"`
		} `json:"product_name"`
	}
	if err := json.Unmarshal(extracted, &label); err != nil {
		return ""
	}
	if label.ProductName.Value == nil {
		return ""
	}
	return *label.ProductName.Value
}
