package assistant

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/benfaruna/medverify/internal/platform/db/dbgen"
)

// conversationSummaryRow is the shared shape of the list and single-read
// queries. sqlc generates two structurally identical row types, so the store
// maps both into this one before the domain layer sees them.
type conversationSummaryRow struct {
	ScanID      uuid.UUID
	Status      string
	Language    string
	ArchivedAt  *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Extracted   []byte
	VerdictCode string
	Preview     string
	LastTurnAt  time.Time
}

// ListConversations returns the tenant's packs, newest activity first.
func (s *Store) ListConversations(ctx context.Context, clientKey string, archivedOnly bool, limit int) ([]ConversationSummary, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := s.queries.ListConversations(ctx, dbgen.ListConversationsParams{
		ClientKey:    clientKey,
		ArchivedOnly: archivedOnly,
		RowLimit:     int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("assistant: list conversations: %w", err)
	}
	out := make([]ConversationSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, conversationSummaryFromRow(conversationSummaryRow{
			ScanID: row.ScanID, Status: row.Status, Language: row.Language,
			ArchivedAt: row.ArchivedAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			Extracted: row.Extracted, VerdictCode: row.VerdictCode, Preview: row.Preview,
			LastTurnAt: row.LastTurnAt,
		}))
	}
	return out, nil
}

// GetConversationSummary returns one tenant-scoped pack or found=false.
func (s *Store) GetConversationSummary(ctx context.Context, scanID uuid.UUID, clientKey string) (ConversationSummary, bool, error) {
	row, err := s.queries.GetConversationSummary(ctx, dbgen.GetConversationSummaryParams{
		ClientKey: clientKey,
		ScanID:    scanID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ConversationSummary{}, false, nil
	}
	if err != nil {
		return ConversationSummary{}, false, fmt.Errorf("assistant: load conversation summary: %w", err)
	}
	return conversationSummaryFromRow(conversationSummaryRow{
		ScanID: row.ScanID, Status: row.Status, Language: row.Language,
		ArchivedAt: row.ArchivedAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		Extracted: row.Extracted, VerdictCode: row.VerdictCode, Preview: row.Preview,
		LastTurnAt: row.LastTurnAt,
	}), true, nil
}

// SetConversationArchived updates the soft-delete marker and returns the new
// summary. found=false means the scan does not exist for this tenant.
func (s *Store) SetConversationArchived(ctx context.Context, scanID uuid.UUID, clientKey string, archived bool) (ConversationSummary, bool, error) {
	rows, err := s.queries.SetScanArchived(ctx, dbgen.SetScanArchivedParams{
		Archived:  archived,
		ScanID:    scanID,
		ClientKey: clientKey,
	})
	if err != nil {
		return ConversationSummary{}, false, fmt.Errorf("assistant: archive conversation: %w", err)
	}
	if rows == 0 {
		return ConversationSummary{}, false, nil
	}
	return s.GetConversationSummary(ctx, scanID, clientKey)
}
